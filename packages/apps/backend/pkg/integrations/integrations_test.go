package integrations

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type IntegrationsSuite struct {
	test.Suite
}

func TestIntegrationsSuite(t *testing.T) {
	suite.Run(t, &IntegrationsSuite{Suite: test.NewSuite()})
}

func (s *IntegrationsSuite) TestAs() {
	chat := &fakeChatInstallation{}
	querier, supportedErr := As[ChatChannelQuerier](chat)
	s.Require().NoError(supportedErr)
	s.Same(chat, querier)

	plain := &fakeInstallation{}
	_, unsupportedErr := As[ChatChannelQuerier](plain)
	s.ErrorIs(unsupportedErr, ErrCapabilityNotSupported)
}

func (s *IntegrationsSuite) TestLookupInstallationAs() {
	chat := &fakeChatInstallation{}
	found := mocks.NewMockInstalledIntegrationGetter(s.T())
	found.EXPECT().GetInstalledIntegration(mock.Anything, mock.Anything).Return(chat, nil)
	querier, foundErr := LookupInstallationAs[ChatChannelQuerier](s.T().Context(), found, uuid.New())
	s.Require().NoError(foundErr)
	s.Same(chat, querier)

	missing := mocks.NewMockInstalledIntegrationGetter(s.T())
	missing.EXPECT().GetInstalledIntegration(mock.Anything, mock.Anything).Return(nil, errs.ErrNotFound)
	_, missingErr := LookupInstallationAs[ChatChannelQuerier](s.T().Context(), missing, uuid.New())
	s.ErrorIs(missingErr, errs.ErrNotFound)
}

func (s *IntegrationsSuite) TestConfiguredCapabilities() {
	notConfigured := errors.New("no data source")
	s.Equal([]string{CapabilityLogs}, ConfiguredCapabilities(newFakeLogReader(nil)))
	s.Empty(ConfiguredCapabilities(newFakeLogReader(notConfigured)))
	s.Equal([]string{CapabilityMetrics}, ConfiguredCapabilities(newFakeMetricReader(nil)))
	s.Equal([]string{CapabilityRepositories}, ConfiguredCapabilities(&fakeRepositoryReader{}))
	s.Empty(ConfiguredCapabilities(&fakeRepositoryReader{unavailable: notConfigured}))
	s.Equal([]string{CapabilityWatchMetrics}, ConfiguredCapabilities(&fakeWatchReader{datasource: "metrics:1"}))
	s.Empty(ConfiguredCapabilities(&fakeWatchReader{}), "a watch reader without a data source")
	s.Empty(ConfiguredCapabilities(&fakeInstallation{}))
}

// loaded is the resolution of an installation that loaded.
func loaded(ii rez.InstalledIntegration) rez.InstallationResolution {
	return rez.InstallationResolution{ID: ii.Integration().ID, Installation: ii}
}

// failed is the resolution of an installation that failed to load, of a definition with the capabilities.
func (s *IntegrationsSuite) failed(capabilities ...string) rez.InstallationResolution {
	definition := mocks.NewMockIntegrationDefinition(s.T())
	definition.EXPECT().Capabilities().Return(capabilities).Maybe()
	return rez.InstallationResolution{ID: uuid.New(), Definition: definition, Err: errors.New("invalid installation config")}
}

func (s *IntegrationsSuite) TestSourceAvailability() {
	reporter := &fakeInstallation{capabilities: []string{CapabilityDeployments}}
	reader := newFakeLogReader(nil)
	unconfigured := newFakeLogReader(errors.New("no logs data source configured"))
	cases := map[string]struct {
		resolved    []rez.InstallationResolution
		deployments rezai.SourceState
		logs        rezai.SourceState
		logsReason  string
	}{
		"nothing installed": {
			deployments: rezai.SourceUnavailable, logs: rezai.SourceUnavailable, logsReason: "no logs integration installed",
		},
		"a reporter and a reader settle it despite an unrelated failure": {
			resolved:    []rez.InstallationResolution{loaded(reporter), loaded(reader), s.failed("chat_context")},
			deployments: rezai.SourceAvailable, logs: rezai.SourceAvailable,
		},
		"a reporter settles presence despite a failed possible reporter": {
			resolved:    []rez.InstallationResolution{s.failed(CapabilityDeployments), loaded(reporter)},
			deployments: rezai.SourceAvailable, logs: rezai.SourceUnavailable, logsReason: "no logs integration installed",
		},
		"a failed possible reader or reporter leaves it unknown": {
			resolved:    []rez.InstallationResolution{loaded(reader), s.failed(CapabilityDeployments, CapabilityLogs)},
			deployments: rezai.SourceUnknown, logs: rezai.SourceUnknown,
		},
		"an unconfigured reader gives its own reason": {
			resolved:    []rez.InstallationResolution{loaded(unconfigured), loaded(&fakeInstallation{})},
			deployments: rezai.SourceUnavailable, logs: rezai.SourceUnavailable, logsReason: "no logs data source configured",
		},
	}
	for name, tc := range cases {
		deployments := ReportedFeature(tc.resolved, CapabilityDeployments)
		s.Equal(tc.deployments, deployments.State, name)
		s.Equal(tc.deployments == rezai.SourceAvailable, deployments.Available, name)

		sources, logs := LogSources(tc.resolved)
		s.Equal(tc.logs, logs.State, name)
		if tc.logsReason != "" {
			s.Equal(tc.logsReason, logs.Reason, name)
		}
		if tc.logs == rezai.SourceAvailable {
			s.Require().Len(sources, 1, name)
			s.Same(reader, sources[0].Querier, name)
		}
	}
}

func (s *IntegrationsSuite) TestSelectLogSource() {
	const displayName = "Checkout"
	first, second, third := newFakeLogReader(nil), newFakeLogReader(nil), newFakeLogReader(nil)
	candidate := func(reader *fakeLogReader, aliases ...string) LogCandidate {
		return LogCandidate{Source: &LogSource{Installation: reader.intg, Querier: reader}, Aliases: aliases}
	}
	incomplete := LogCandidate{Source: &LogSource{Installation: third.intg, Querier: third}, Incomplete: true}
	incompleteMatch := incomplete
	incompleteMatch.Aliases = []string{"service=checkout"}

	cases := map[string]struct {
		candidates []LogCandidate
		selected   *fakeLogReader
		service    LogServiceName
		wantErr    error
	}{
		"a usable alias wins over display name candidates": {
			candidates: []LogCandidate{candidate(first, "stale=checkout"), candidate(second, "service=checkout-api")},
			selected:   second, service: LogServiceName{Value: "checkout-api", FromAlias: true},
		},
		"a single candidate falls back to the display name": {
			candidates: []LogCandidate{candidate(first, "stale=checkout")},
			selected:   first, service: LogServiceName{Value: displayName},
		},
		"several fallback candidates are ambiguous": {
			candidates: []LogCandidate{candidate(first), candidate(second)},
			wantErr:    ErrSeveralLogSources,
		},
		"several alias matches are ambiguous": {
			candidates: []LogCandidate{candidate(first, "service=checkout"), candidate(second, "service=checkout")},
			wantErr:    ErrSeveralLogSources,
		},
		"an incomplete lookup blocks a sole match": {
			candidates: []LogCandidate{candidate(first, "service=checkout"), incomplete},
			wantErr:    ErrSelectionIncomplete,
		},
		"an incomplete lookup blocks a display name fallback": {
			candidates: []LogCandidate{incomplete},
			wantErr:    ErrSelectionIncomplete,
		},
		"two matches are ambiguous whatever an incomplete lookup holds": {
			candidates: []LogCandidate{candidate(first, "service=checkout"), candidate(second, "service=checkout"), incomplete},
			wantErr:    ErrSeveralLogSources,
		},
		"a match among an incomplete lookup's loaded aliases makes a second match": {
			candidates: []LogCandidate{candidate(first, "service=checkout"), incompleteMatch},
			wantErr:    ErrSeveralLogSources,
		},
		"an incomplete lookup's own match is not selected": {
			candidates: []LogCandidate{incompleteMatch},
			wantErr:    ErrSelectionIncomplete,
		},
	}
	for name, tc := range cases {
		selection, selectErr := SelectLogSource(tc.candidates, displayName)
		if tc.wantErr != nil {
			s.ErrorIs(selectErr, tc.wantErr, name)
			continue
		}
		s.Require().NoError(selectErr, name)
		s.Same(tc.selected, selection.Source.Querier, name)
		s.Equal(tc.service, selection.Source.Querier.LogServiceName(selection.Service), name)
	}
}

func (s *IntegrationsSuite) TestSelectAlertingRuleSource() {
	const name, expression = "HighErrors", "errors > 0.05"
	rule := AlertingRule{Name: name, Query: expression}
	candidate := func(rules ...AlertingRule) AlertingRuleCandidate {
		return AlertingRuleCandidate{Source: &MetricSource{Querier: newFakeMetricReader(nil)}, Rules: rules}
	}
	lookupFailed := AlertingRuleCandidate{Source: &MetricSource{Querier: newFakeMetricReader(nil)}, LookupFailed: true}
	matching := candidate(rule, rule)

	selected, selectErr := SelectAlertingRuleSource([]AlertingRuleCandidate{candidate(AlertingRule{Name: name, Query: "errors > 0.1"}), matching}, name, expression)
	s.Require().NoError(selectErr, "several matching rules on one source count once")
	s.Same(matching.Source, selected)

	cases := map[string]struct {
		candidates []AlertingRuleCandidate
		wantErr    error
	}{
		"no source reports the rule":       {candidates: []AlertingRuleCandidate{candidate(AlertingRule{Name: "LowErrors", Query: expression})}, wantErr: ErrNoAlertingRule},
		"competing sources":                {candidates: []AlertingRuleCandidate{matching, candidate(rule)}, wantErr: ErrSeveralAlertingRuleSources},
		"a failed lookup could compete":    {candidates: []AlertingRuleCandidate{matching, lookupFailed}, wantErr: ErrSelectionIncomplete},
		"a failed lookup could be a match": {candidates: []AlertingRuleCandidate{lookupFailed}, wantErr: ErrSelectionIncomplete},
	}
	for caseName, tc := range cases {
		_, caseErr := SelectAlertingRuleSource(tc.candidates, name, expression)
		s.ErrorIs(caseErr, tc.wantErr, caseName)
	}
}

type fakeInstallation struct {
	capabilities []string
}

func (ii *fakeInstallation) Integration() *ent.Integration {
	return &ent.Integration{Name: "fake"}
}

func (ii *fakeInstallation) Config() rez.IntegrationInstallationConfig {
	return nil
}

func (ii *fakeInstallation) Capabilities() []string {
	return ii.capabilities
}

type fakeChatInstallation struct {
	fakeInstallation
}

func (ii *fakeChatInstallation) ListChatChannels(context.Context, ListChatChannelsParams) (*ChatChannelPage, error) {
	return &ChatChannelPage{}, nil
}

// fakeLogReader is an installation that reads logs, unless unavailable says why it cannot. It reads a service by
// its first alias of the form service=<value>.
type fakeLogReader struct {
	fakeInstallation
	intg        *ent.Integration
	unavailable error
}

func newFakeLogReader(unavailable error) *fakeLogReader {
	return &fakeLogReader{intg: &ent.Integration{ID: uuid.New(), Name: "fake"}, unavailable: unavailable}
}

func (r *fakeLogReader) LogServiceName(service LogService) LogServiceName {
	for _, alias := range service.Aliases {
		if value, found := strings.CutPrefix(alias, "service="); found {
			return LogServiceName{Value: value, FromAlias: true}
		}
	}
	return LogServiceName{Value: service.DisplayName}
}

func (r *fakeLogReader) Integration() *ent.Integration {
	return r.intg
}

func (r *fakeLogReader) SearchLogs(context.Context, LogSearchParams) (*LogSearchResult, error) {
	return &LogSearchResult{}, nil
}

func (r *fakeLogReader) CountLogs(context.Context, LogCountParams) (*LogCountResult, error) {
	return &LogCountResult{}, nil
}

func (r *fakeLogReader) CheckLogsAvailable() error {
	return r.unavailable
}

type fakeDirectMessageSender struct {
	fakeInstallation
}

func (ii *fakeDirectMessageSender) SendDirectMessage(context.Context, *ent.User, *DirectMessage) error {
	return nil
}

func (ii *fakeDirectMessageSender) DirectMessageDescription() string {
	return "a chat direct message"
}

func (s *IntegrationsSuite) TestDirectMessageSendersDescription() {
	unresolved := []error{errors.New("invalid installation config")}
	cases := map[string]struct {
		senders     DirectMessageSenders
		description string
		known       bool
	}{
		"a sender":                        {senders: DirectMessageSenders{Senders: []DirectMessageSender{&fakeDirectMessageSender{}}}, description: "a chat direct message", known: true},
		"a sender and an unresolved one":  {senders: DirectMessageSenders{Senders: []DirectMessageSender{&fakeDirectMessageSender{}}, Unresolved: unresolved}, description: "a chat direct message", known: true},
		"no sender":                       {senders: DirectMessageSenders{}, known: true},
		"only an unresolved installation": {senders: DirectMessageSenders{Unresolved: unresolved}, known: false},
	}
	for name, tc := range cases {
		description, known := tc.senders.Description()
		s.Equal(tc.description, description, name)
		s.Equal(tc.known, known, name)
	}
}

// fakeMetricReader is an installation that reads metrics, unless unavailable says why it cannot.
type fakeMetricReader struct {
	fakeInstallation
	intg        *ent.Integration
	unavailable error
}

func newFakeMetricReader(unavailable error) *fakeMetricReader {
	return &fakeMetricReader{intg: &ent.Integration{ID: uuid.New(), Name: "fake"}, unavailable: unavailable}
}

func (r *fakeMetricReader) Integration() *ent.Integration {
	return r.intg
}

func (r *fakeMetricReader) ListMetricNames(context.Context, MetricNamesParams) (*MetricNamesResult, error) {
	return &MetricNamesResult{}, nil
}

func (r *fakeMetricReader) QueryMetricRange(context.Context, MetricRangeParams) (*MetricRangeResult, error) {
	return &MetricRangeResult{}, nil
}

func (r *fakeMetricReader) ListAlertingRules(context.Context, string) ([]AlertingRule, error) {
	return nil, nil
}

func (r *fakeMetricReader) CheckMetricsAvailable() error {
	return r.unavailable
}

// fakeWatchReader is an installation that reads watch metrics from its data source, when it has one.
type fakeWatchReader struct {
	fakeInstallation
	datasource string
}

func (r *fakeWatchReader) WatchDatasource() (string, error) {
	return r.datasource, nil
}

func (r *fakeWatchReader) VerifyWatchMetric(context.Context, WatchMetricVerifyParams) (*WatchMetricVerification, error) {
	return &WatchMetricVerification{}, nil
}

func (r *fakeWatchReader) ReadWatchBuckets(context.Context, WatchBucketReadParams) (*WatchBucketReadResult, error) {
	return &WatchBucketReadResult{}, nil
}

// fakeRepositoryReader is an installation that reads repositories, unless unavailable says why it cannot.
type fakeRepositoryReader struct {
	fakeInstallation
	unavailable error
}

func (r *fakeRepositoryReader) CheckRepositoriesAvailable() error {
	return r.unavailable
}

func (r *fakeRepositoryReader) ReadsRepository(rez.ProviderResourceRef) bool {
	return r.unavailable == nil
}

func (r *fakeRepositoryReader) CompareRevisions(context.Context, CompareRevisionsParams) (*RevisionComparison, error) {
	return &RevisionComparison{}, nil
}

func (s *IntegrationsSuite) TestResolveGrant() {
	current := &ent.Integration{ID: uuid.New(), AuthorizationID: uuid.New()}
	ref := GrantRefOf(current)
	resolve := func(lookupErr error) (*ent.Integration, error) {
		lookup := mocks.NewMockIntegrationService(s.T())
		params := rez.LookupInstallationParams{ID: ref.IntegrationID, AuthorizationID: ref.AuthorizationID}
		if lookupErr != nil {
			lookup.EXPECT().LookupInstallation(mock.Anything, params).Return(nil, lookupErr)
		} else {
			lookup.EXPECT().LookupInstallation(mock.Anything, params).Return(current, nil)
		}
		return ResolveGrant(s.T().Context(), lookup, ref)
	}

	resolved, resolveErr := resolve(nil)
	s.Require().NoError(resolveErr)
	s.Equal(current, resolved)

	_, endedErr := resolve(&ent.NotFoundError{})
	s.Require().ErrorIs(endedErr, ErrAuthorizationEnded, "deleted, or set up again since")

	_, failedErr := resolve(errors.New("connection reset"))
	s.Require().Error(failedErr)
	s.NotErrorIs(failedErr, ErrAuthorizationEnded, "a failed lookup is retried")

	_, incompleteErr := ResolveGrant(s.T().Context(), mocks.NewMockIntegrationService(s.T()), GrantRef{IntegrationID: ref.IntegrationID})
	s.Require().ErrorIs(incompleteErr, errs.ErrInvalidInput)
}
