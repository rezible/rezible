package integrations

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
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
	found := fakeInstallationGetter{installed: chat}
	querier, foundErr := LookupInstallationAs[ChatChannelQuerier](s.T().Context(), found, uuid.New())
	s.Require().NoError(foundErr)
	s.Same(chat, querier)

	missing := fakeInstallationGetter{installedErr: errs.ErrNotFound}
	_, missingErr := LookupInstallationAs[ChatChannelQuerier](s.T().Context(), missing, uuid.New())
	s.ErrorIs(missingErr, errs.ErrNotFound)
}

func (s *IntegrationsSuite) TestLookupLogSourceChoosesOneInstallation() {
	createdAt := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	oldest := newFakeLogReader(createdAt, "00000000-0000-0000-0000-000000000002", nil)
	tied := newFakeLogReader(createdAt, "00000000-0000-0000-0000-000000000003", nil)
	newer := newFakeLogReader(createdAt.Add(time.Hour), "00000000-0000-0000-0000-000000000001", nil)
	unavailable := newFakeLogReader(createdAt.Add(-time.Hour), "00000000-0000-0000-0000-000000000000", errors.New("no data source"))
	getter := fakeInstallationGetter{all: []rez.InstalledIntegration{newer, tied, unavailable, oldest, &fakeInstallation{}}}
	statedBy := func(stating ...*fakeLogReader) func(*ent.Integration) (bool, error) {
		return func(installation *ent.Integration) (bool, error) {
			return slices.ContainsFunc(stating, func(reader *fakeLogReader) bool { return reader.intg == installation }), nil
		}
	}

	s.Run("the oldest installation that states the service", func() {
		source, lookupErr := LookupLogSource(s.T().Context(), getter, statedBy(newer, tied))
		s.Require().NoError(lookupErr)
		s.Same(tied.intg, source.Installation)
	})

	s.Run("else the oldest that can read logs, ties ordered by ID", func() {
		source, lookupErr := LookupLogSource(s.T().Context(), getter, statedBy())
		s.Require().NoError(lookupErr)
		s.Same(oldest.intg, source.Installation)
	})
}

func (s *IntegrationsSuite) TestLookupAlertingRuleSourceRequiresOneMatchingRule() {
	const expression = "errors > 0.05"
	matching := newFakeMetricReader(nil, AlertingRule{Name: "HighErrors", Query: expression})
	alsoMatching := newFakeMetricReader(nil, AlertingRule{Name: "HighErrors", Query: expression})
	otherExpression := newFakeMetricReader(nil, AlertingRule{Name: "HighErrors", Query: "errors > 0.1"})
	otherName := newFakeMetricReader(nil, AlertingRule{Name: "LowErrors", Query: expression})
	unavailable := newFakeMetricReader(errors.New("no metrics data source configured"), AlertingRule{Name: "HighErrors", Query: expression})
	lookup := func(installed ...rez.InstalledIntegration) (*MetricSource, error) {
		getter := fakeInstallationGetter{all: installed}
		return LookupAlertingRuleSource(s.T().Context(), getter, "HighErrors", expression)
	}

	source, lookupErr := lookup(otherExpression, matching, otherName, unavailable, &fakeInstallation{})
	s.Require().NoError(lookupErr)
	s.Same(matching.intg, source.Installation)

	_, mismatchErr := lookup(otherExpression, otherName)
	s.ErrorIs(mismatchErr, ErrNoAlertingRule)
	_, severalErr := lookup(matching, alsoMatching)
	s.ErrorIs(severalErr, ErrSeveralAlertingRuleSources)

	var reason *UnavailableError
	_, noneErr := lookup(&fakeInstallation{})
	s.Require().ErrorAs(noneErr, &reason)
	s.Equal("no metrics source is connected", reason.Reason)
	_, unavailableErr := lookup(unavailable)
	s.Require().ErrorAs(unavailableErr, &reason)
	s.Equal("no metrics data source configured", reason.Reason)
	s.Zero(unavailable.listed, "an unavailable source is not asked for rules")
}

type fakeInstallationGetter struct {
	installed    rez.InstalledIntegration
	all          []rez.InstalledIntegration
	installedErr error
}

func (g fakeInstallationGetter) GetInstalledIntegration(context.Context, uuid.UUID) (rez.InstalledIntegration, error) {
	return g.installed, g.installedErr
}

func (g fakeInstallationGetter) ListAllInstalled(context.Context) ([]rez.InstalledIntegration, error) {
	return g.all, nil
}

type fakeInstallation struct{}

func (ii *fakeInstallation) Integration() *ent.Integration {
	return &ent.Integration{Name: "fake"}
}

func (ii *fakeInstallation) Config() rez.IntegrationInstallationConfig {
	return nil
}

func (ii *fakeInstallation) Capabilities() []string {
	return nil
}

type fakeChatInstallation struct {
	fakeInstallation
}

func (ii *fakeChatInstallation) ListChatChannels(context.Context, ListChatChannelsParams) (*ChatChannelPage, error) {
	return &ChatChannelPage{}, nil
}

// fakeLogReader is an installation that reads logs, unless unavailable says why it cannot.
type fakeLogReader struct {
	fakeInstallation
	intg        *ent.Integration
	unavailable error
}

func newFakeLogReader(createdAt time.Time, id string, unavailable error) *fakeLogReader {
	intg := &ent.Integration{ID: uuid.MustParse(id), Name: "fake", CreatedAt: createdAt}
	return &fakeLogReader{intg: intg, unavailable: unavailable}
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

// fakeMetricReader is an installation that reports alerting rules, unless unavailable says why it cannot read
// metrics.
type fakeMetricReader struct {
	fakeInstallation
	intg        *ent.Integration
	unavailable error
	rules       []AlertingRule
	listed      int
}

func newFakeMetricReader(unavailable error, rules ...AlertingRule) *fakeMetricReader {
	return &fakeMetricReader{intg: &ent.Integration{ID: uuid.New(), Name: "fake"}, unavailable: unavailable, rules: rules}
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

func (r *fakeMetricReader) ListAlertingRules(_ context.Context, alertName string) ([]AlertingRule, error) {
	r.listed++
	return slices.DeleteFunc(slices.Clone(r.rules), func(rule AlertingRule) bool { return rule.Name != alertName }), nil
}

func (r *fakeMetricReader) CheckMetricsAvailable() error {
	return r.unavailable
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
