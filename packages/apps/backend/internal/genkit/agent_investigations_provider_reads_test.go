package genkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sync"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/firebase/genkit/go/ai"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cl "github.com/rezible/rezible/ent/changelink"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test/mocks"
)

// fakeInstallation is an installed integration with only capabilities.
type fakeInstallation struct {
	intg         *ent.Integration
	capabilities []string
}

func newFakeInstallation(provider string, capabilities ...string) *fakeInstallation {
	intg := &ent.Integration{ID: uuid.New(), Provider: provider, Name: provider}
	return &fakeInstallation{intg: intg, capabilities: capabilities}
}

func resolutions(installed ...rez.InstalledIntegration) []rez.InstallationResolution {
	resolved := make([]rez.InstallationResolution, len(installed))
	for index, ii := range installed {
		resolved[index] = rez.InstallationResolution{ID: ii.Integration().ID, Installation: ii}
	}
	return resolved
}

func (f *fakeInstallation) Integration() *ent.Integration             { return f.intg }
func (f *fakeInstallation) Config() rez.IntegrationInstallationConfig { return nil }
func (f *fakeInstallation) Capabilities() []string                    { return f.capabilities }

// fakeLogReader is an installation that reads logs labelled service. It reads a service by its first alias, else
// its display name, and records each read it is asked for.
type fakeLogReader struct {
	*fakeInstallation
	unavailable string
	readErr     error
	// lines, when set, are what a search returns instead of one line at the range's end.
	lines []integrations.LogLine
	// points are what a count returns.
	points []integrations.MetricPoint

	mu       sync.Mutex
	searches []integrations.LogSearchParams
	counts   []integrations.LogCountParams
}

// newFakeLogReader returns a log reader; a nonempty unavailable is why its logs cannot be read.
func newFakeLogReader(unavailable string) *fakeLogReader {
	return &fakeLogReader{fakeInstallation: newFakeInstallation("provider-a", "logs"), unavailable: unavailable}
}

func (f *fakeLogReader) CheckLogsAvailable() error {
	if f.unavailable != "" {
		return errors.New(f.unavailable)
	}
	return nil
}

func (f *fakeLogReader) LogServiceName(service integrations.LogService) integrations.LogServiceName {
	if len(service.Aliases) > 0 {
		return integrations.LogServiceName{Value: service.Aliases[0], FromAlias: true}
	}
	return integrations.LogServiceName{Value: service.DisplayName}
}

func (f *fakeLogReader) record(service integrations.LogServiceName, start, end time.Time) integrations.ReadRecord {
	query := fmt.Sprintf("{service=%q}", service.Value)
	return integrations.ReadRecord{
		DataSourceUID: "logs",
		Query:         query,
		Start:         start,
		End:           end,
		RanAt:         end,
		Limits:        []string{"reached the limit of 1 lines; more may exist"},
		ExploreURL:    "https://example.com/explore?query=" + query,
	}
}

func (f *fakeLogReader) SearchLogs(_ context.Context, params integrations.LogSearchParams) (*integrations.LogSearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, params)
	if f.readErr != nil {
		return nil, f.readErr
	}
	service := f.LogServiceName(params.Service)
	lines := f.lines
	if lines == nil {
		lines = []integrations.LogLine{{Time: params.End, Line: "upstream timeout", Labels: map[string]string{"service": service.Value}}}
	}
	result := &integrations.LogSearchResult{
		Service: service,
		Lines:   lines,
		Read:    f.record(service, params.Start, params.End),
	}
	return result, nil
}

func (f *fakeLogReader) CountLogs(_ context.Context, params integrations.LogCountParams) (*integrations.LogCountResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts = append(f.counts, params)
	if f.readErr != nil {
		return nil, f.readErr
	}
	service := f.LogServiceName(params.Service)
	record := f.record(service, params.Start, params.End)
	record.Step = time.Minute
	return &integrations.LogCountResult{Service: service, Points: f.points, Read: record}, nil
}

func (f *fakeLogReader) reads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.searches) + len(f.counts)
}

// providerReadFixture is an open situation's investigation reading a checkout-api service through a log reader.
type providerReadFixture struct {
	h        *investigationHarness
	reader   *fakeLogReader
	service  *ent.KnowledgeEntity
	openedAt time.Time
}

func (s *AiRuntimeSuite) newProviderReadFixture() *providerReadFixture {
	h := s.newInvestigationHarness()
	openedAt := h.clock.Now().Add(-2 * time.Hour)
	h.invocation.providerReadWindow = &rezai.ProviderReadWindow{Start: openedAt.Add(-rezai.ProviderReadLeadIn)}
	service := &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryContainer,
		Kind:     "service",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "Checkout API"},
	}
	return &providerReadFixture{h: h, reader: newFakeLogReader(""), service: service, openedAt: openedAt}
}

// expectService makes the service readable, with the given aliases from the log reader's installation.
func (f *providerReadFixture) expectService(resourceRefs ...string) {
	f.h.knowledge.EXPECT().GetEntity(mock.Anything, f.service.ID, rez.KnowledgeEntityExpand{}).Return(f.service, nil)
	f.h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(f.reader), nil)
	aliases := &ent.ListResult[ent.KnowledgeSubjectAlias]{}
	for _, ref := range resourceRefs {
		aliases.Data = append(aliases.Data, &ent.KnowledgeSubjectAlias{ID: uuid.New(), ProviderResourceRef: ref})
	}
	f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, mock.Anything).Return(aliases, nil)
}

// expectRecorded records reads as started with the given used count, and collects their outcomes.
func (f *providerReadFixture) expectRecorded(used int) (uuid.UUID, *[]rez.FinishProviderReadParams) {
	readID := uuid.New()
	f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.Anything).
		Return(&ent.ProviderRead{ID: readID}, used, nil)
	var finished []rez.FinishProviderReadParams
	f.h.providerReads.EXPECT().FinishProviderRead(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.FinishProviderReadParams) error {
			finished = append(finished, params)
			return nil
		})
	return readID, &finished
}

func (f *providerReadFixture) search(start, end time.Time) rezai.SearchLogsArgs {
	return rezai.SearchLogsArgs{
		Service: f.service.ID.String(),
		Start:   start.Format(time.RFC3339),
		End:     end.Format(time.RFC3339),
	}
}

// runInvestigationToolResult runs the named tool through the error result middleware, as the agent's turn does,
// and decodes its result.
func (s *AiRuntimeSuite) runInvestigationToolResult(ctx context.Context, h *investigationHarness, name string, input any, output any) {
	hooks, hooksErr := (&toolErrorResultMiddleware{}).New(ctx)
	s.Require().NoError(hooksErr)
	for _, tool := range h.invocation.makeTools() {
		if tool.Name() != name {
			continue
		}
		params := &ai.ToolParams{Request: &ai.ToolRequest{Name: name, Input: input}, Tool: tool}
		resp, runErr := hooks.WrapTool(ctx, params, func(ctx context.Context, params *ai.ToolParams) (*ai.MultipartToolResponse, error) {
			return params.Tool.RunRawMultipart(ctx, params.Request.Input)
		})
		var result any
		if ai.IsToolFailError(runErr) {
			// The tool loop answers a tool error with its message, as the agent sees it.
			result = map[string]string{"error": runErr.Error()}
		} else {
			s.Require().NoError(runErr, "the turn continues")
			result = resp.Output
		}
		encoded, encodeErr := json.Marshal(result)
		s.Require().NoError(encodeErr)
		s.Require().NoError(json.Unmarshal(encoded, output))
		return
	}
	s.FailNow("tool not offered: " + name)
}

// requireErrorResult requires a result carrying only a nonempty error that contains the given text.
func (s *AiRuntimeSuite) requireErrorResult(result map[string]any, contains string) {
	s.T().Helper()
	errorText, isText := result["error"].(string)
	s.Require().True(isText && errorText != "" && len(result) == 1, "result %v carries only an error", result)
	s.Contains(errorText, contains)
}

func (s *AiRuntimeSuite) TestProviderReadsRefused() {
	ctx := s.T().Context()

	s.Run("before the window", func() {
		f := s.newProviderReadFixture()
		f.h.knowledge.EXPECT().GetEntity(mock.Anything, f.service.ID, rez.KnowledgeEntityExpand{}).Return(f.service, nil)
		start := f.openedAt.Add(-rezai.ProviderReadLeadIn - time.Minute)
		var result map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(start, start.Add(time.Hour)), &result)
		s.requireErrorResult(result, "window")
	})

	s.Run("after the situation closed", func() {
		f := s.newProviderReadFixture()
		closedAt := f.openedAt.Add(time.Hour)
		f.h.invocation.providerReadWindow.End = &closedAt
		f.h.knowledge.EXPECT().GetEntity(mock.Anything, f.service.ID, rez.KnowledgeEntityExpand{}).Return(f.service, nil)
		var result map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.CountLogsTool.Name(), f.search(closedAt.Add(-time.Hour), closedAt.Add(time.Minute)), &result)
		s.requireErrorResult(result, "window")
	})

	s.Run("not a service", func() {
		f := s.newProviderReadFixture()
		f.service.Category = kne.CategorySignal
		f.service.Kind = "alert"
		f.h.knowledge.EXPECT().GetEntity(mock.Anything, f.service.ID, rez.KnowledgeEntityExpand{}).Return(f.service, nil)
		var result map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, f.openedAt.Add(time.Hour)), &result)
		s.requireErrorResult(result, "not a service")
	})

	// An installation's own reason its logs are unavailable reaches the agent.
	unavailableReason := "reason-from-the-installation"
	for name, tc := range map[string]struct {
		installed []rez.InstalledIntegration
		contains  string
	}{
		"no logs integration installed": {installed: []rez.InstalledIntegration{newFakeInstallation("provider-b", "deployments")}},
		"logs unavailable":              {installed: []rez.InstalledIntegration{newFakeLogReader(unavailableReason)}, contains: unavailableReason},
	} {
		s.Run(name, func() {
			f := s.newProviderReadFixture()
			f.h.knowledge.EXPECT().GetEntity(mock.Anything, f.service.ID, rez.KnowledgeEntityExpand{}).Return(f.service, nil)
			f.h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(tc.installed...), nil)
			var result map[string]any
			s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, f.openedAt.Add(time.Hour)), &result)
			s.requireErrorResult(result, tc.contains)
		})
	}
	// None of the refusals recorded a read: the provider read service mocks expect no calls.
}

func (s *AiRuntimeSuite) TestLogReadAliasLookup() {
	ctx := s.T().Context()
	onPage := func(page int) any {
		return mock.MatchedBy(func(params rez.ListKnowledgeSubjectAliasesParams) bool { return params.Page == page })
	}

	s.Run("every page of aliases is loaded", func() {
		f := s.newProviderReadFixture()
		f.h.knowledge.EXPECT().GetEntity(mock.Anything, f.service.ID, rez.KnowledgeEntityExpand{}).Return(f.service, nil)
		f.h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(f.reader), nil)
		total := logAliasPageSize + 1
		first := &ent.ListResult[ent.KnowledgeSubjectAlias]{Total: total}
		for range logAliasPageSize {
			first.Data = append(first.Data, &ent.KnowledgeSubjectAlias{ProviderResourceRef: "first-page"})
		}
		second := &ent.ListResult[ent.KnowledgeSubjectAlias]{Total: total, Data: []*ent.KnowledgeSubjectAlias{{ProviderResourceRef: "second-page"}}}
		f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, onPage(1)).Return(first, nil).Once()
		f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, onPage(2)).Return(second, nil).Once()
		f.expectRecorded(1)

		var result rezai.SearchLogsToolResult
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, f.openedAt.Add(time.Hour)), &result)
		s.Require().Len(f.reader.searches, 1)
		s.Contains(f.reader.searches[0].Service.Aliases, "second-page")
	})

	s.Run("aliases that change between pages are incomplete", func() {
		f := s.newProviderReadFixture()
		f.h.knowledge.EXPECT().GetEntity(mock.Anything, f.service.ID, rez.KnowledgeEntityExpand{}).Return(f.service, nil)
		f.h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(f.reader), nil)
		first := &ent.ListResult[ent.KnowledgeSubjectAlias]{Total: logAliasPageSize + 1}
		for range logAliasPageSize {
			first.Data = append(first.Data, &ent.KnowledgeSubjectAlias{ProviderResourceRef: "first-page"})
		}
		// One alias of the first page was withdrawn, so the last alias moved onto the first page, unread.
		second := &ent.ListResult[ent.KnowledgeSubjectAlias]{Total: logAliasPageSize}
		f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, onPage(1)).Return(first, nil).Once()
		f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, onPage(2)).Return(second, nil).Once()

		var result map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, f.openedAt.Add(time.Hour)), &result)
		s.requireErrorResult(result, "could not be loaded")
		s.Zero(f.reader.reads(), "no log query is sent")
	})

	s.Run("a failed lookup refuses the read", func() {
		f := s.newProviderReadFixture()
		f.h.knowledge.EXPECT().GetEntity(mock.Anything, f.service.ID, rez.KnowledgeEntityExpand{}).Return(f.service, nil)
		f.h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(f.reader), nil)
		f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, mock.Anything).Return(nil, errors.New("connection reset"))

		var result map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, f.openedAt.Add(time.Hour)), &result)
		s.requireErrorResult(result, "could not be loaded")
		s.Zero(f.reader.reads(), "no log query is sent")
	})
}

func (s *AiRuntimeSuite) TestProviderReadsOfAnyService() {
	ctx := s.T().Context()
	f := s.newProviderReadFixture()
	// The service is not one of a situation's entities: the window is all the read is held to.
	f.expectService()
	readID, _ := f.expectRecorded(1)

	var result rezai.SearchLogsToolResult
	s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, f.openedAt.Add(time.Hour)), &result)

	s.Equal(readID.String(), result.ProviderReadRef)
	s.Equal(f.service.ID.String(), result.ServiceRef)
	s.Len(result.Items, 1)
	s.Equal(rezai.MaxProviderReadsPerTurn-1, result.BudgetRemaining)
}

func (s *AiRuntimeSuite) TestProviderReadsByServiceName() {
	ctx := s.T().Context()
	byName := func(f *providerReadFixture, name string) rezai.SearchLogsArgs {
		input := f.search(f.openedAt, f.openedAt.Add(time.Hour))
		input.Service = name
		return input
	}
	expectNamed := func(f *providerReadFixture, matches ...*ent.KnowledgeEntity) {
		params := rez.ListKnowledgeEntitiesParams{
			ListParams:           ent.ListParams{PageSize: analysisToolMaxPageSize},
			Categories:           []kne.Category{kne.CategoryContainer},
			LinkingAttribute:     projections.LinkingAttributeServiceName,
			LinkingValueContains: "checkout",
		}
		f.h.knowledge.EXPECT().ListEntities(mock.Anything, params).
			Return(&ent.ListResult[ent.KnowledgeEntity]{Data: matches, Total: len(matches)}, nil)
	}

	s.Run("one match is read", func() {
		f := s.newProviderReadFixture()
		expectNamed(f, f.service)
		f.h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(f.reader), nil)
		f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, mock.Anything).Return(&ent.ListResult[ent.KnowledgeSubjectAlias]{}, nil)
		f.expectRecorded(1)
		var result rezai.SearchLogsToolResult
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), byName(f, "Checkout"), &result)
		s.Equal(f.service.ID.String(), result.ServiceRef)
		s.Equal(1, f.reader.reads())
	})

	s.Run("several matches are refused with their refs", func() {
		f := s.newProviderReadFixture()
		worker := &ent.KnowledgeEntity{
			ID:       uuid.New(),
			Category: kne.CategoryContainer,
			Kind:     "service",
			State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout-worker"},
		}
		expectNamed(f, f.service, worker)
		var result map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), byName(f, "checkout"), &result)
		s.requireErrorResult(result, "Several services")
		s.requireErrorResult(result, f.service.ID.String())
		s.requireErrorResult(result, worker.ID.String())
	})

	s.Run("no match is refused", func() {
		f := s.newProviderReadFixture()
		expectNamed(f)
		var result map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.CountLogsTool.Name(), byName(f, "checkout"), &result)
		s.requireErrorResult(result, `No service's name contains "checkout".`)
	})
	// Neither refusal recorded a read: the provider read service mocks expect no calls.
}

func (s *AiRuntimeSuite) TestProviderReadBudgetRefusalSkipsTheProvider() {
	ctx := s.T().Context()
	f := s.newProviderReadFixture()
	f.expectService()
	budgetErr := rezai.Refusal(fmt.Sprintf("This turn has used its budget of %d provider reads.", rezai.MaxProviderReadsPerTurn))
	f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.Anything).Return(nil, 0, budgetErr)

	var result map[string]any
	s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, f.openedAt.Add(time.Hour)), &result)

	s.requireErrorResult(result, "budget")
	s.Zero(f.reader.reads(), "the provider is not called")
}

func (s *AiRuntimeSuite) TestProviderReadsAreRecorded() {
	ctx := s.T().Context()

	s.Run("succeeded", func() {
		f := s.newProviderReadFixture()
		f.expectService("checkout-api")
		readID, finished := f.expectRecorded(4)
		f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.Anything).Unset()
		f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.MatchedBy(func(params rez.StartProviderReadParams) bool {
			return params.AgentTurnID == f.h.invocation.turnID &&
				params.ToolName == rezai.CountLogsTool.Name() &&
				params.SubjectEntityID != nil && *params.SubjectEntityID == f.service.ID &&
				params.IntegrationID == f.reader.Integration().ID
		})).Return(&ent.ProviderRead{ID: readID}, 4, nil)

		input := rezai.CountLogsArgs{
			Service:  f.service.ID.String(),
			Start:    f.openedAt.Format(time.RFC3339),
			End:      f.openedAt.Add(time.Hour).Format(time.RFC3339),
			Contains: "timeout",
		}
		var raw map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.CountLogsTool.Name(), input, &raw)
		s.NotContains(raw, "read", "the read record is not returned to the agent")
		var result rezai.CountLogsToolResult
		encoded, encodeErr := json.Marshal(raw)
		s.Require().NoError(encodeErr)
		s.Require().NoError(json.Unmarshal(encoded, &result))

		s.Equal(readID.String(), result.ProviderReadRef)
		s.Equal([]string{"reached the limit of 1 lines; more may exist"}, result.Limits)
		s.Equal(rezai.MaxProviderReadsPerTurn-4, result.BudgetRemaining)
		s.NotEmpty(result.Note, "a service with no lines says so")

		s.Require().Len(*finished, 1)
		outcome := (*finished)[0]
		s.Equal(readID, outcome.ID)
		s.Empty(outcome.Error)
		var storedRecord rezai.ProviderReadRecord
		s.Require().NoError(json.Unmarshal(outcome.Read, &storedRecord))
		s.Equal(`{service="checkout-api"}`, storedRecord.Query)
		s.Equal(f.openedAt, storedRecord.Start)
		s.Equal("1m0s", storedRecord.Step)
		s.NotEmpty(storedRecord.SourceURL, "the stored record keeps the source link")
		s.NotEmpty(storedRecord.Limits)
	})

	s.Run("search lines collapsed", func() {
		f := s.newProviderReadFixture()
		end := f.openedAt.Add(time.Hour)
		at := func(seconds int) time.Time { return end.Add(-time.Duration(seconds) * time.Second) }
		labels := func(pod string) map[string]string {
			return map[string]string{"service": "checkout-api", "level": "ERROR", "pod": pod}
		}
		f.reader.lines = []integrations.LogLine{
			{Time: at(1), Line: "charge failed request=0d7c3e0a-1b2c-4d5e-8f90-123456789abc trace=4bf92f3577b34da6", Labels: labels("a")},
			{Time: at(2), Line: "GET /pay 200 in 18ms", Labels: labels("b")},
			{Time: at(3), Line: "charge failed request=7a1e9c44-0b6d-4f2a-9e31-fedcba987654 trace=a3ce929d0e0e4736", Labels: labels("a")},
			{Time: at(4), Line: "GET /pay 502 in 3020ms", Labels: labels("b")},
			{Time: at(5), Line: "GET /pay 200 in 18ms", Labels: labels("b")},
			{Time: at(6), Line: "charge failed request=5e2f8a10-3c4d-4e5f-a617-0123456789ab trace=00f067aa0ba902b7", Labels: labels("b")},
		}
		f.expectService("checkout-api")
		_, finished := f.expectRecorded(1)

		var raw map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, end), &raw)
		s.NotContains(raw, "read", "the read record is not returned to the agent")
		encoded, encodeErr := json.Marshal(raw)
		s.Require().NoError(encodeErr)
		var result rezai.SearchLogsToolResult
		s.Require().NoError(json.Unmarshal(encoded, &result))

		s.Equal(map[string]string{"service": "checkout-api", "level": "ERROR"}, result.Labels, "shared labels are hoisted")
		chargeEarliest, okEarliest := at(3), at(5)
		s.Equal([]rezai.ProviderReadItem{
			{Ref: "1", Time: at(1), Text: "charge failed request=0d7c3e0a-1b2c-4d5e-8f90-123456789abc trace=4bf92f3577b34da6", Labels: map[string]string{"pod": "a"}, Count: 2, Earliest: &chargeEarliest},
			{Ref: "2", Time: at(2), Text: "GET /pay 200 in 18ms", Labels: map[string]string{"pod": "b"}, Count: 2, Earliest: &okEarliest},
			{Ref: "3", Time: at(4), Text: "GET /pay 502 in 3020ms", Labels: map[string]string{"pod": "b"}},
			{Ref: "4", Time: at(6), Text: "charge failed request=5e2f8a10-3c4d-4e5f-a617-0123456789ab trace=00f067aa0ba902b7", Labels: map[string]string{"pod": "b"}},
		}, result.Items, "repeats merge wherever they are, identifiers do not keep lines apart, status codes and other labels do")
		s.Equal([]string{"reached the limit of 1 lines; more may exist"}, result.Limits)

		s.Require().Len(*finished, 1)
		var storedRecord rezai.ProviderReadRecord
		s.Require().NoError(json.Unmarshal((*finished)[0].Read, &storedRecord))
		s.NotEmpty(storedRecord.SourceURL, "the stored record keeps the source link")
	})

	s.Run("counted points as items", func() {
		f := s.newProviderReadFixture()
		f.reader.points = []integrations.MetricPoint{
			{Time: f.openedAt, Value: 4},
			{Time: f.openedAt.Add(time.Minute), Value: 0},
		}
		f.expectService("checkout-api")
		f.expectRecorded(1)
		readRange := time.Hour + 30*time.Second
		input := rezai.CountLogsArgs{
			Service: f.service.ID.String(),
			Start:   f.openedAt.Format(time.RFC3339),
			End:     f.openedAt.Add(readRange).Format(time.RFC3339),
		}
		var result rezai.CountLogsToolResult
		s.runInvestigationToolResult(ctx, f.h, rezai.CountLogsTool.Name(), input, &result)

		s.Require().Len(f.reader.counts, 1)
		step := f.reader.counts[0].Step
		s.Require().Positive(step)
		s.LessOrEqual(int(math.Ceil(float64(readRange)/float64(step))), rezai.MaxCountLogsPoints, "the step keeps the read within the points a count returns")

		four, zero := 4.0, 0.0
		s.Equal([]rezai.ProviderReadItem{
			{Ref: "1", Time: f.openedAt, Value: &four},
			{Ref: "2", Time: f.openedAt.Add(time.Minute), Value: &zero},
		}, result.Items, "points get refs 1 to N in order")
	})

	s.Run("failed by the provider", func() {
		f := s.newProviderReadFixture()
		const diagnostic = "provider-diagnostic-marker"
		f.reader.readErr = errors.New("logs: " + diagnostic)
		f.expectService()
		readID, finished := f.expectRecorded(1)

		var result map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, f.openedAt.Add(time.Hour)), &result)

		s.requireErrorResult(result, "The provider read failed")
		s.NotContains(result["error"], diagnostic, "the provider's error stays out of the refusal")
		s.Require().Len(*finished, 1)
		s.Equal(readID, (*finished)[0].ID)
		s.Contains((*finished)[0].Error, diagnostic, "and is kept with the read")
	})

	s.Run("refused by a provider read limit", func() {
		f := s.newProviderReadFixture()
		f.expectService()
		search := f.search(f.openedAt, f.openedAt.Add(time.Hour))
		search.Limit = integrations.MaxLogSearchLimit + 1
		tooLong := f.search(f.openedAt.Add(-integrations.MaxTelemetryReadRange-time.Minute), f.openedAt)

		for _, input := range []rezai.SearchLogsArgs{search, tooLong} {
			var result map[string]any
			s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), input, &result)
			s.requireErrorResult(result, "limit")
		}
		s.Zero(f.reader.reads())
		// Not recorded: the provider read service mock expects no calls.
	})
}

func (s *AiRuntimeSuite) TestCitingProviderReadItems() {
	ctx := s.T().Context()
	f := s.newProviderReadFixture()
	end := f.openedAt.Add(time.Hour)
	at := func(seconds int) time.Time { return end.Add(-time.Duration(seconds) * time.Second) }
	f.reader.lines = []integrations.LogLine{
		{Time: at(1), Line: "request completed", Labels: map[string]string{"service": "checkout-api", "pod": "a"}},
		{Time: at(2), Line: "upstream timeout", Labels: map[string]string{"service": "checkout-api", "pod": "b"}},
		{Time: at(3), Line: "retrying", Labels: map[string]string{"service": "checkout-api", "pod": "a"}},
		{Time: at(4), Line: "upstream reset", Labels: map[string]string{"service": "checkout-api", "pod": "b"}},
	}
	f.expectService("checkout-api")
	readID, _ := f.expectRecorded(1)
	var searched rezai.SearchLogsToolResult
	s.runInvestigationToolResult(ctx, f.h, rezai.SearchLogsTool.Name(), f.search(f.openedAt, end), &searched)
	s.Require().Equal(readID.String(), searched.ProviderReadRef)

	turn := &ent.AgentTurn{ID: f.h.invocation.turnID}
	report := &ent.InvestigationReport{ID: uuid.New(), Edges: ent.InvestigationReportEdges{AgentTurn: turn}}
	cited := map[uuid.UUID][]schematypes.ProviderReadItem{
		readID: {{Ref: "2", Time: at(2), Text: "upstream timeout", Labels: map[string]string{"service": "checkout-api", "pod": "b"}}},
	}
	f.h.outputs.EXPECT().PublishInvestigationReport(mock.Anything, mock.Anything, mock.MatchedBy(func(params rez.PublishInvestigationReportParams) bool {
		return len(params.EvidenceIDs) == 1 && params.EvidenceIDs[0] == readID && reflect.DeepEqual(params.CitedItems, cited)
	})).Return(report, nil).Twice()

	var published map[string]any
	publish := func(refs ...string) {
		published = nil
		input := rezai.PublishInvestigationReportToolInput{Text: "Checkout timed out.", Summary: "Checkout timed out.", EvidenceRefs: refs, NextChecks: []rezai.InvestigationNextCheck{}}
		s.runInvestigationToolResult(ctx, f.h, rezai.PublishInvestigationReportTool.Name(), input, &published)
	}
	publish(searched.ProviderReadRef + "#2")
	s.NotContains(published, "error", "the read is cited with its item and the shared labels")

	publish(searched.ProviderReadRef + "#9")
	s.requireErrorResult(published, "no item")

	refs := make([]string, 4)
	for index := range refs {
		refs[index] = fmt.Sprintf("%s#%d", searched.ProviderReadRef, index+1)
	}
	publish(refs...)
	s.requireErrorResult(published, "at most 3 items")

	// A later invocation finds the read's items in the session's stored tool response, loading it once.
	f.h.invocation.readItems = make(map[uuid.UUID]providerReadItems)
	var output map[string]any
	encoded, encodeErr := json.Marshal(searched)
	s.Require().NoError(encodeErr)
	s.Require().NoError(json.Unmarshal(encoded, &output))
	stored := &ent.AgentMessage{Content: []*ai.Part{ai.NewToolResponsePart(&ai.ToolResponse{Name: rezai.SearchLogsTool.Name(), Output: output})}}
	f.h.sessions.EXPECT().ListAgentMessages(mock.Anything, mock.Anything).
		Return(&ent.ListResult[ent.AgentMessage]{Data: []*ent.AgentMessage{stored}, Total: 1}, nil).
		Once()

	publish(searched.ProviderReadRef + "#2")
	s.NotContains(published, "error", "an earlier read is cited with its item and the shared labels")

	publish(searched.ProviderReadRef + "#9")
	s.requireErrorResult(published, "no item")

	publish(uuid.NewString() + "#1")
	s.requireErrorResult(published, "not a provider read of this investigation")
}

func (s *AiRuntimeSuite) TestProviderReadServiceIdentity() {
	ctx := s.T().Context()
	count := func(f *providerReadFixture) rezai.CountLogsToolResult {
		f.expectRecorded(1)
		input := rezai.CountLogsArgs{
			Service: f.service.ID.String(),
			Start:   f.openedAt.Format(time.RFC3339),
			End:     f.openedAt.Add(time.Hour).Format(time.RFC3339),
		}
		var result rezai.CountLogsToolResult
		s.runInvestigationToolResult(ctx, f.h, rezai.CountLogsTool.Name(), input, &result)
		return result
	}

	s.Run("the display name and the installation's aliases are passed", func() {
		f := s.newProviderReadFixture()
		f.expectService("checkout-api", "checkout")
		var aliasPredicates []predicate.KnowledgeSubjectAlias
		f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, mock.Anything).Unset()
		f.h.knowledge.EXPECT().ListSubjectAliases(mock.Anything, mock.Anything).
			RunAndReturn(func(_ context.Context, params rez.ListKnowledgeSubjectAliasesParams) (*ent.ListResult[ent.KnowledgeSubjectAlias], error) {
				aliasPredicates = params.Predicates
				return &ent.ListResult[ent.KnowledgeSubjectAlias]{Data: []*ent.KnowledgeSubjectAlias{
					{ID: uuid.New(), ProviderResourceRef: "checkout-api"},
					{ID: uuid.New(), ProviderResourceRef: "checkout"},
				}}, nil
			})

		result := count(f)

		s.Require().Len(f.reader.counts, 1)
		want := integrations.LogService{DisplayName: "Checkout API", Aliases: []string{"checkout-api", "checkout"}}
		s.Equal(want, f.reader.counts[0].Service)
		selector := sql.Select("*").From(sql.Table(ksa.Table))
		for _, aliasPredicate := range aliasPredicates {
			aliasPredicate(selector)
		}
		_, args := selector.Query()
		installation := f.reader.Integration()
		s.Equal([]any{f.service.ID, installation.Provider, installation.ID.String()}, args[:3], "only the log installation's aliases")
		s.Equal("checkout-api", result.ServiceName, "read by the alias")
	})

	s.Run("without aliases, the display name is read by", func() {
		f := s.newProviderReadFixture()
		f.expectService()

		result := count(f)

		s.Equal("Checkout API", result.ServiceName)
		s.NotEmpty(result.Note)
		s.NotContains(result.Note, f.reader.Integration().Provider, "agent-facing text names no provider")
	})
}

func (s *AiRuntimeSuite) TestListChanges() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	deployedAt := time.Date(2026, 6, 1, 9, 30, 0, 0, time.UTC)
	production := &ent.Environment{ID: uuid.New(), DisplayName: "Production"}
	deployment := rez.ChangePoint{
		ChangePoint: &ent.ChangePoint{ID: uuid.New(), Edges: ent.ChangePointEdges{Environment: production}},
		Involvement: &ent.ChangePointInvolvement{EvidenceID: uuid.New()},
	}
	staging := &ent.Environment{ID: uuid.New(), DisplayName: "Staging"}
	stagingDeployment := rez.ChangePoint{
		ChangePoint: &ent.ChangePoint{ID: uuid.New(), Edges: ent.ChangePointEdges{Environment: staging}},
		Involvement: &ent.ChangePointInvolvement{EvidenceID: uuid.New()},
	}
	euID, stagingEUID := uuid.New(), uuid.New()
	mergedAt := deployedAt.Add(-10 * time.Minute)
	change := rez.LinkedMergedChange{
		Proposal:             &ent.ChangeProposal{ID: uuid.New(), Title: "Shrink the payments pool", MergedAt: &mergedAt, Number: 7, Author: "alice"},
		RepositoryEvidenceID: uuid.New(),
		Link:                 cl.MatchMethodCompareRange,
	}
	coverage := dcd.LinkageCoveragePartialTruncated

	serviceID := uuid.New()
	service := &ent.KnowledgeEntity{ID: serviceID, Category: kne.CategoryContainer, Kind: "service"}
	h.knowledge.EXPECT().GetEntity(mock.Anything, serviceID, rez.KnowledgeEntityExpand{}).Return(service, nil)
	params := rez.ListServiceChangesParams{
		ServiceEntityID:  serviceID,
		Start:            deployedAt.Add(-time.Hour),
		End:              deployedAt.Add(time.Hour),
		EnvironmentScope: &rez.EnvironmentScope{EnvironmentID: production.ID, SegmentIDs: []uuid.UUID{euID, uuid.Nil}},
	}
	repositoryID := uuid.New()
	listed := &rez.ServiceChanges{Deployments: []rez.ServiceDeployment{{
		Deployment:                deployment,
		DeployedAt:                deployedAt,
		Relation:                  rez.EnvironmentScopeMayOverlap,
		Status:                    "succeeded",
		Sha:                       "abc123",
		Version:                   "v42",
		URL:                       "https://ci.example.com/42",
		RepositoryEntityID:        &repositoryID,
		RepositoryName:            "acme/checkout",
		RepositorySeenByCodeForge: true,
		LinkageCoverage:           &coverage,
		MergedChanges:             []rez.LinkedMergedChange{change},
	}}}
	listed.OtherEnvironments = []rez.ServiceDeployment{{
		Deployment: stagingDeployment,
		DeployedAt: deployedAt,
		Segment:    &rez.EnvironmentScopeSegment{ID: stagingEUID, Path: []string{"EU", "Cell 3"}},
		Relation:   rez.EnvironmentScopeDifferent,
	}}
	h.changePoints.EXPECT().ListServiceChanges(mock.Anything, params).Return(listed, nil)
	reporter := newFakeInstallation("provider-b", integrations.CapabilityDeployments)
	h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(reporter), nil).Once()
	input := rezai.ListChangesArgs{
		Service:     serviceID.String(),
		Start:       params.Start.Format(time.RFC3339),
		End:         params.End.Format(time.RFC3339),
		Environment: production.ID.String(),
		Segments:    []string{euID.String(), ""},
	}
	var result rezai.TextToolResult
	s.runInvestigationToolResult(ctx, h, rezai.ListChangesTool.Name(), input, &result)

	for _, ref := range []uuid.UUID{deployment.Involvement.EvidenceID, change.RepositoryEvidenceID} {
		s.Contains(result.Text, ref.String())
	}
	for _, field := range []string{`environment_scope="Production · segment not stated" relation=may_overlap`, `environment_scope="Staging · EU / Cell 3" segment=` + stagingEUID.String() + ` relation=different`, "succeeded", "abc123", "v42", "https://ci.example.com/42", "acme/checkout", "compare_range", "merged_change_coverage=partial_truncated", "7", "Shrink the payments pool", "alice"} {
		s.Contains(result.Text, field)
	}
	s.NotContains(result.Text, "note:", "reported deployments need no note")
	// Not a provider read: the provider read service mock expects no calls.

	s.Run("an incomplete deployment check is noted", func() {
		definition := mocks.NewMockIntegrationDefinition(s.T())
		definition.EXPECT().Capabilities().Return([]string{integrations.CapabilityDeployments})
		failed := rez.InstallationResolution{ID: uuid.New(), Definition: definition, Err: errors.New("invalid installation config")}
		h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return([]rez.InstallationResolution{failed}, nil).Times(2)
		var noted rezai.TextToolResult
		s.runInvestigationToolResult(ctx, h, rezai.ListChangesTool.Name(), input, &noted)
		s.Contains(noted.Text, "deployments may be missing")
		s.Contains(noted.Text, "abc123", "the stored deployments are still listed")

		long := *listed
		long.Deployments = slices.Repeat(listed.Deployments, 200)
		h.changePoints.EXPECT().ListServiceChanges(mock.Anything, mock.Anything).Unset()
		h.changePoints.EXPECT().ListServiceChanges(mock.Anything, params).Return(&long, nil).Once()
		var cut rezai.TextToolResult
		s.runInvestigationToolResult(ctx, h, rezai.ListChangesTool.Name(), input, &cut)
		s.Contains(cut.Text, analysisToolTruncationMarker, "the listing is cut")
		s.Contains(cut.Text, "deployments may be missing", "and keeps its note")
	})

	s.Run("invalid service", func() {
		h.changePoints.EXPECT().ListServiceChanges(mock.Anything, mock.Anything).Unset()
		h.changePoints.EXPECT().ListServiceChanges(mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("%w: not a known service", errs.ErrInvalidInput))
		var invalid map[string]any
		s.runInvestigationToolResult(ctx, h, rezai.ListChangesTool.Name(), input, &invalid)
		s.requireErrorResult(invalid, "not a known service")
	})

	s.Run("segments without an environment", func() {
		withoutEnvironment := input
		withoutEnvironment.Environment = ""
		var invalid map[string]any
		s.runInvestigationToolResult(ctx, h, rezai.ListChangesTool.Name(), withoutEnvironment, &invalid)
		s.requireErrorResult(invalid, "need an environment")
	})
}

func (s *AiRuntimeSuite) TestListServices() {
	ctx := s.T().Context()
	h := s.newInvestigationHarness()
	payments := &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryContainer,
		Kind:     "service",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "payments-api"},
	}
	checkout := &ent.KnowledgeEntity{
		ID:       uuid.New(),
		Category: kne.CategoryContainer,
		Kind:     "service",
		State:    schematypes.KnowledgeGraphSubjectState{DisplayName: "checkout-api"},
	}
	listing := func(contains string, page ent.ListParams) rez.ListKnowledgeEntitiesParams {
		return rez.ListKnowledgeEntitiesParams{
			ListParams:           page,
			Categories:           []kne.Category{kne.CategoryContainer},
			LinkingAttribute:     projections.LinkingAttributeServiceName,
			LinkingValueContains: contains,
		}
	}
	firstPage := ent.ListParams{Page: 1, PageSize: 25}
	h.knowledge.EXPECT().ListEntities(mock.Anything, listing("payments-api", firstPage)).
		Return(&ent.ListResult[ent.KnowledgeEntity]{Data: []*ent.KnowledgeEntity{payments}, Total: 1}, nil)
	h.knowledge.EXPECT().ListEntities(mock.Anything, listing("", ent.ListParams{Page: 2, PageSize: 1})).
		Return(&ent.ListResult[ent.KnowledgeEntity]{Data: []*ent.KnowledgeEntity{checkout}, Total: 3}, nil)
	h.knowledge.EXPECT().ListEntities(mock.Anything, listing("orders", firstPage)).
		Return(&ent.ListResult[ent.KnowledgeEntity]{}, nil)

	var named rezai.TextToolResult
	s.runInvestigationToolResult(ctx, h, rezai.ListServicesTool.Name(), rezai.ListServicesArgs{Name: "Payments_API"}, &named)
	s.Contains(named.Text, payments.ID.String(), "the name is normalized")
	s.Equal(1, named.Total)

	var all rezai.TextToolResult
	s.runInvestigationToolResult(ctx, h, rezai.ListServicesTool.Name(), rezai.ListServicesArgs{Page: 2, PageSize: 1}, &all)
	s.Contains(all.Text, checkout.ID.String(), "no name lists every service")
	s.Equal(3, all.Total)
	s.True(all.HasMore)

	var none rezai.TextToolResult
	s.runInvestigationToolResult(ctx, h, rezai.ListServicesTool.Name(), rezai.ListServicesArgs{Name: "orders"}, &none)
	s.Equal(`No service's name contains "orders".`, none.Text)

	var invalid map[string]any
	s.runInvestigationToolResult(ctx, h, rezai.ListServicesTool.Name(), rezai.ListServicesArgs{Name: "--"}, &invalid)
	s.requireErrorResult(invalid, "no name once normalized")
	// Which entities hold the attribute is a query: see the query service's TestListEntitiesByLinkingAttribute.
}

// fakeMetricReader is an installation that reads metrics: it reports its alerting rules, answers each range
// query with its series, and records each query it is asked for.
type fakeMetricReader struct {
	*fakeInstallation
	rules    []integrations.AlertingRule
	rulesErr error
	series   []integrations.MetricSeries
	readErr  error

	mu      sync.Mutex
	queries []integrations.MetricRangeParams
}

func newFakeMetricReader(rules ...integrations.AlertingRule) *fakeMetricReader {
	return &fakeMetricReader{fakeInstallation: newFakeInstallation("provider-m"), rules: rules}
}

func (f *fakeMetricReader) CheckMetricsAvailable() error {
	return nil
}

func (f *fakeMetricReader) ListMetricNames(context.Context, integrations.MetricNamesParams) (*integrations.MetricNamesResult, error) {
	return &integrations.MetricNamesResult{}, nil
}

func (f *fakeMetricReader) ListAlertingRules(_ context.Context, alertName string) ([]integrations.AlertingRule, error) {
	if f.rulesErr != nil {
		return nil, f.rulesErr
	}
	var named []integrations.AlertingRule
	for _, rule := range f.rules {
		if rule.Name == alertName {
			named = append(named, rule)
		}
	}
	return named, nil
}

func (f *fakeMetricReader) QueryMetricRange(_ context.Context, params integrations.MetricRangeParams) (*integrations.MetricRangeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, params)
	read := integrations.ReadRecord{
		DataSourceUID: "prometheus",
		Query:         params.Query,
		Start:         params.Start,
		End:           params.End,
		Step:          params.Step,
		RanAt:         params.End,
		ExploreURL:    "https://example.com/explore",
	}
	if f.readErr != nil {
		return &integrations.MetricRangeResult{Read: read}, f.readErr
	}
	return &integrations.MetricRangeResult{Series: f.series, Read: read}, nil
}

func (f *fakeMetricReader) queried() []integrations.MetricRangeParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queries
}

const testAlertExpression = `sum(rate(http_requests_total{code=~"5.."}[5m])) > 0.05`

// signalMetricFixture is an open situation's investigation reading the metric of the alert it observes.
type signalMetricFixture struct {
	h         *investigationHarness
	reader    *fakeMetricReader
	alertID   uuid.UUID
	episodeID uuid.UUID
	metric    *rez.ObservationMetric
	openedAt  time.Time
}

func (s *AiRuntimeSuite) newSignalMetricFixture() *signalMetricFixture {
	h := s.newInvestigationHarness()
	openedAt := h.clock.Now().Add(-2 * time.Hour)
	h.invocation.providerReadWindow = &rezai.ProviderReadWindow{Start: openedAt.Add(-rezai.ProviderReadLeadIn)}
	f := &signalMetricFixture{
		h:         h,
		reader:    newFakeMetricReader(integrations.AlertingRule{Name: "CheckoutHighErrorRate", Query: testAlertExpression}),
		alertID:   uuid.New(),
		episodeID: uuid.New(),
		openedAt:  openedAt,
		metric: &rez.ObservationMetric{
			SourceName:       "CheckoutHighErrorRate",
			Expression:       testAlertExpression,
			ExpressionOrigin: "http://prometheus:9090",
			StartedAt:        openedAt.Add(-10 * time.Minute),
			ActiveLabels:     []map[string]string{{"service": "checkout-api"}},
		},
	}
	h.invocation.metricSources[f.alertID] = rez.SituationObservationRef{AlertEpisodeID: f.episodeID}
	return f
}

// expectAlert makes the alert's episode readable once, with the given installations.
func (f *signalMetricFixture) expectAlert(installed ...rez.InstalledIntegration) {
	f.h.situations.EXPECT().ReadObservationMetric(mock.Anything, rez.SituationObservationRef{AlertEpisodeID: f.episodeID}).Return(f.metric, nil).Once()
	f.h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(installed...), nil).Maybe()
}

func (f *signalMetricFixture) args(start, end string) rezai.ReadSignalMetricArgs {
	return rezai.ReadSignalMetricArgs{Signal: f.alertID.String(), Start: start, End: end}
}

func (s *AiRuntimeSuite) TestSignalMetricRefusalsDoNotCount() {
	ctx := s.T().Context()
	// Which source runs the expression is integrations.SelectAlertingRuleSource's: see its tests. Its refusals
	// here show a source refusal is kept for the turn like the others.
	for name, tc := range map[string]struct {
		setup func(*signalMetricFixture) []rez.InstalledIntegration
		text  string
	}{
		"no expression": {
			setup: func(f *signalMetricFixture) []rez.InstalledIntegration {
				f.metric.Expression = ""
				return []rez.InstalledIntegration{f.reader}
			},
			text: "This alert's notifications include no query Rezible can run.",
		},
		"a mismatched expression": {
			setup: func(f *signalMetricFixture) []rez.InstalledIntegration {
				f.reader.rules[0].Query = `sum(rate(http_requests_total{code=~"5.."}[5m])) > 0.1`
				return []rez.InstalledIntegration{f.reader}
			},
			text: "No connected metrics source reports a rule with this alert's expression, so it is not run.",
		},
		"a rule lookup that failed": {
			setup: func(f *signalMetricFixture) []rez.InstalledIntegration {
				f.reader.rulesErr = errors.New("provider-diagnostic-marker")
				return []rez.InstalledIntegration{f.reader}
			},
			text: "rules could not be read",
		},
		"nothing left after the cut": {
			setup: func(f *signalMetricFixture) []rez.InstalledIntegration {
				f.metric.StartedAt = f.openedAt.Add(-30 * time.Hour)
				f.metric.FinishedAt = new(f.openedAt.Add(-26 * time.Hour))
				return []rez.InstalledIntegration{f.reader}
			},
			text: "The range has no time within this situation's read window.",
		},
	} {
		s.Run(name, func() {
			f := s.newSignalMetricFixture()
			f.expectAlert(tc.setup(f)...)

			for range 2 {
				var result map[string]any
				s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), f.args("", ""), &result)
				s.requireErrorResult(result, tc.text)
				s.NotContains(result["error"], "provider-diagnostic-marker", "a provider's error stays out of the refusal")
			}
			// The episode was read once: the second call was refused from the first's refusal. The provider read
			// service mocks expect no calls, so neither counted.
			s.Empty(f.reader.queried(), "a refused expression never reaches the source")
		})
	}

	for name, signal := range map[string]string{
		"a ref that is not an alert of this situation": uuid.NewString(),
		"a ref that does not resolve":                  "not-a-ref",
		"an empty ref":                                 "",
	} {
		s.Run(name, func() {
			f := s.newSignalMetricFixture()
			var result map[string]any
			s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), rezai.ReadSignalMetricArgs{Signal: signal}, &result)
			s.requireErrorResult(result, "not an alert of this situation")
		})
	}

	// The provider does not enforce the tool's schema; the tool's own schema check and parsing reject malformed
	// arguments before a read is recorded.
	for name, tc := range map[string]struct {
		input     func(*signalMetricFixture) map[string]any
		readAlert bool
		contains  string
	}{
		"a missing signal": {
			input:    func(*signalMetricFixture) map[string]any { return map[string]any{} },
			contains: "signal is required",
		},
		"an unparseable start": {
			input: func(f *signalMetricFixture) map[string]any {
				return map[string]any{"signal": f.alertID.String(), "start": "an hour ago"}
			},
			readAlert: true,
			contains:  "start must be an RFC 3339 time",
		},
		"an unparseable end": {
			input: func(f *signalMetricFixture) map[string]any {
				return map[string]any{"signal": f.alertID.String(), "end": "2026-13-01"}
			},
			readAlert: true,
			contains:  "end must be an RFC 3339 time",
		},
	} {
		s.Run(name, func() {
			f := s.newSignalMetricFixture()
			if tc.readAlert {
				f.expectAlert(f.reader)
			}
			var result map[string]any
			s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), tc.input(f), &result)
			s.requireErrorResult(result, tc.contains)
			s.Empty(f.reader.queried(), "a malformed read never reaches the source")
		})
	}
}

func (s *AiRuntimeSuite) TestSignalMetricRanges() {
	ctx := s.T().Context()
	at := func(t time.Time) string { return t.Format(time.RFC3339) }

	type expected struct {
		start, end time.Time
		limits     []string
	}
	for name, tc := range map[string]struct {
		setup      func(*signalMetricFixture)
		start, end func(*signalMetricFixture) string
		expected   func(*signalMetricFixture) expected
	}{
		"neither endpoint": {
			expected: func(f *signalMetricFixture) expected {
				return expected{start: f.metric.StartedAt.Add(-time.Hour), end: f.h.clock.Now()}
			},
		},
		"only start": {
			start: func(f *signalMetricFixture) string { return at(f.openedAt.Add(-10 * time.Hour)) },
			expected: func(f *signalMetricFixture) expected {
				start := f.openedAt.Add(-10 * time.Hour)
				return expected{start: start, end: start.Add(6 * time.Hour), limits: []string{"kept the 6 hours after start"}}
			},
		},
		"only end": {
			end: func(f *signalMetricFixture) string { return at(f.openedAt) },
			expected: func(f *signalMetricFixture) expected {
				return expected{start: f.metric.StartedAt.Add(-time.Hour), end: f.openedAt}
			},
		},
		"a long episode keeps its last 6 hours": {
			setup: func(f *signalMetricFixture) { f.metric.StartedAt = f.openedAt.Add(-20 * time.Hour) },
			expected: func(f *signalMetricFixture) expected {
				return expected{start: f.h.clock.Now().Add(-6 * time.Hour), end: f.h.clock.Now(), limits: []string{"kept the last 6 hours"}}
			},
		},
		"a still-firing alert on a closed situation ends at the close": {
			setup: func(f *signalMetricFixture) {
				closedAt := f.openedAt.Add(time.Hour)
				f.h.invocation.providerReadWindow.End = &closedAt
			},
			expected: func(f *signalMetricFixture) expected {
				return expected{
					start:  f.metric.StartedAt.Add(-time.Hour),
					end:    f.openedAt.Add(time.Hour),
					limits: []string{"the default end was moved to the end of the provider read window"},
				}
			},
		},
	} {
		s.Run(name, func() {
			f := s.newSignalMetricFixture()
			if tc.setup != nil {
				tc.setup(f)
			}
			f.expectAlert(f.reader)
			f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.Anything).Return(&ent.ProviderRead{ID: uuid.New()}, 1, nil)
			f.h.providerReads.EXPECT().FinishProviderRead(mock.Anything, mock.Anything).Return(nil)
			args := f.args("", "")
			if tc.start != nil {
				args.Start = tc.start(f)
			}
			if tc.end != nil {
				args.End = tc.end(f)
			}

			var result rezai.ReadSignalMetricToolResult
			s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), args, &result)

			want := tc.expected(f)
			s.Require().Len(f.reader.queried(), 1)
			query := f.reader.queried()[0]
			s.True(want.start.Equal(query.Start), "start %s, want %s", query.Start, want.start)
			s.True(want.end.Equal(query.End), "end %s, want %s", query.End, want.end)
			s.Equal(want.limits, result.Limits)
		})
	}

	for name, tc := range map[string]struct {
		setup      func(*signalMetricFixture)
		start, end func(*signalMetricFixture) string
		contains   string
	}{
		"a supplied start outside the window": {
			start:    func(f *signalMetricFixture) string { return at(f.openedAt.Add(-25 * time.Hour)) },
			end:      func(f *signalMetricFixture) string { return at(f.openedAt.Add(-23 * time.Hour)) },
			contains: "window",
		},
		"a supplied range over 6 hours": {
			start:    func(f *signalMetricFixture) string { return at(f.openedAt.Add(-10 * time.Hour)) },
			end:      func(f *signalMetricFixture) string { return at(f.openedAt) },
			contains: "limit",
		},
		"an inverted supplied range": {
			start:    func(f *signalMetricFixture) string { return at(f.openedAt) },
			end:      func(f *signalMetricFixture) string { return at(f.openedAt.Add(-time.Hour)) },
			contains: "end must be after start",
		},
	} {
		s.Run(name, func() {
			f := s.newSignalMetricFixture()
			if tc.setup != nil {
				tc.setup(f)
			}
			f.expectAlert(f.reader)
			args := f.args("", "")
			if tc.start != nil {
				args.Start = tc.start(f)
			}
			if tc.end != nil {
				args.End = tc.end(f)
			}

			var result map[string]any
			s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), args, &result)
			s.requireErrorResult(result, tc.contains)
			s.Empty(f.reader.queried())
			f.h.integrations.AssertNotCalled(s.T(), "ResolveInstalled", mock.Anything)
		})
	}

	s.Run("a one-sided bound past the episode default does not block a retry", func() {
		f := s.newSignalMetricFixture()
		closedAt := f.openedAt.Add(30 * time.Minute)
		f.metric.FinishedAt = &closedAt
		f.h.situations.EXPECT().ReadObservationMetric(mock.Anything, rez.SituationObservationRef{AlertEpisodeID: f.episodeID}).Return(f.metric, nil).Times(2)
		f.h.integrations.EXPECT().ResolveInstalled(mock.Anything).Return(resolutions(f.reader), nil).Once()
		f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.Anything).Return(&ent.ProviderRead{ID: uuid.New()}, 1, nil).Once()
		f.h.providerReads.EXPECT().FinishProviderRead(mock.Anything, mock.Anything).Return(nil).Once()

		var refused map[string]any
		s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), f.args(at(f.openedAt.Add(time.Hour)), ""), &refused)
		s.requireErrorResult(refused, "end must be after start")
		s.Empty(f.reader.queried())

		var retried rezai.ReadSignalMetricToolResult
		s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), f.args(at(f.openedAt), at(f.openedAt.Add(time.Hour))), &retried)
		s.Require().Len(f.reader.queried(), 1)
	})
}

func (s *AiRuntimeSuite) TestSignalMetricRunsTheAlertExpression() {
	ctx := s.T().Context()
	f := s.newSignalMetricFixture()
	start := f.metric.StartedAt.Add(-time.Hour)
	f.reader.series = []integrations.MetricSeries{{
		Labels: map[string]string{"service": "checkout-api"},
		// A missing step stays missing, a 0 from a bool comparison is kept, and a ratio over a zero denominator is
		// NaN or infinite.
		Points: []integrations.MetricPoint{
			{Time: start, Value: 0},
			{Time: start.Add(2 * time.Minute), Value: 1},
			{Time: start.Add(3 * time.Minute), Value: math.NaN()},
			{Time: start.Add(4 * time.Minute), Value: math.Inf(1)},
			{Time: start.Add(5 * time.Minute), Value: math.Inf(-1)},
		},
	}}
	f.expectAlert(f.reader)
	readID, finished := (&providerReadFixture{h: f.h}).expectRecorded(3)
	f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.Anything).Unset()
	f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.MatchedBy(func(params rez.StartProviderReadParams) bool {
		return params.ToolName == rezai.ReadSignalMetricTool.Name() &&
			params.SubjectEntityID != nil && *params.SubjectEntityID == f.alertID &&
			params.IntegrationID == f.reader.Integration().ID
	})).Return(&ent.ProviderRead{ID: readID}, 3, nil)

	var result rezai.ReadSignalMetricToolResult
	s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), f.args("", ""), &result)

	s.Require().Len(f.reader.queried(), 1)
	query := f.reader.queried()[0]
	s.Equal(testAlertExpression, query.Query, "the expression is sent exactly as stated")
	s.Equal(f.metric.ActiveLabels, query.KeepFirst, "series matching a firing instance are kept first")
	points := int(f.h.clock.Now().Sub(start) / query.Step)
	s.True(points > rezai.SignalMetricPoints/2 && points <= rezai.SignalMetricPoints, "the step gives about %d points, not %d", rezai.SignalMetricPoints, points)

	s.Equal(readID.String(), result.ProviderReadRef)
	s.Equal(f.alertID.String(), result.SignalRef)
	s.Require().Len(result.Series, 1)
	s.Equal([]rezai.ProviderReadItem{
		{Ref: "1.1", Time: start, Value: new(0.0)},
		{Ref: "1.2", Time: start.Add(2 * time.Minute), Value: new(1.0)},
		{Ref: "1.3", Time: start.Add(3 * time.Minute), Text: "NaN"},
		{Ref: "1.4", Time: start.Add(4 * time.Minute), Text: "+Inf"},
		{Ref: "1.5", Time: start.Add(5 * time.Minute), Text: "-Inf"},
	}, result.Series[0].Items, "a value JSON cannot carry is given as Prometheus writes it")

	s.Require().Len(*finished, 1)
	var record rezai.ProviderReadRecord
	s.Require().NoError(json.Unmarshal((*finished)[0].Read, &record))
	s.Equal(testAlertExpression, record.Query)
	s.Equal([]map[string]string{{"service": "checkout-api"}}, record.Series)

	cited, citeErr := f.h.invocation.readItem(ctx, readID, "1.2")
	s.Require().NoError(citeErr)
	s.Equal(map[string]string{"service": "checkout-api"}, cited.Labels, "a cited point carries its series' labels")

	s.Run("no series", func() {
		empty := s.newSignalMetricFixture()
		empty.expectAlert(empty.reader)
		(&providerReadFixture{h: empty.h}).expectRecorded(1)
		var emptyResult rezai.ReadSignalMetricToolResult
		s.runInvestigationToolResult(ctx, empty.h, rezai.ReadSignalMetricTool.Name(), empty.args("", ""), &emptyResult)
		s.Empty(emptyResult.Series)
		s.Equal("No values for this expression in this range.", emptyResult.Note)
	})
}

// introduceAlerts introduces a situation observing an episode of each of the alerts, the first attached first.
func (s *AiRuntimeSuite) introduceAlerts(ctx context.Context, f *signalMetricFixture, alerts map[uuid.UUID]uuid.UUID, order []uuid.UUID) rezai.InvestigationAgentIntroduction {
	situation := &ent.Situation{Title: "Checkout errors", OpenedAt: f.openedAt}
	envelopes := make(map[rez.SituationObservationRef]rez.SituationObservationEnvelope)
	for index, alertID := range order {
		member := &ent.SituationObservation{
			ID:             uuid.New(),
			AlertEpisodeID: new(alerts[alertID]),
			AttachedAt:     f.openedAt.Add(time.Duration(index) * time.Minute),
		}
		situation.Edges.Observations = append(situation.Edges.Observations, member)
		envelopes[member.Ref()] = rez.SituationObservationEnvelope{
			Ref:       member.Ref(),
			Title:     fmt.Sprintf("Alert %02d", index),
			Source:    &rez.SituationObservationEnvelopeSource{ID: uuid.New(), EntityID: new(alertID)},
			StartedAt: f.metric.StartedAt,
			HasMetric: true,
		}
	}
	f.h.expectSituation(situation)
	f.h.expectEnvelopes(envelopes)
	f.h.situations.EXPECT().LoadObservationScopes(mock.Anything, mock.Anything).
		Return(map[rez.SituationObservationRef]*ent.ObservationScope{}, nil)
	f.h.expectOutputs(nil, 0, 0)
	f.h.expectProviderReadContext(0, f.reader)
	return s.introduction(ctx, f.h)
}

func (s *AiRuntimeSuite) TestSignalMetricReadsAnAlertLeftOutOfTheIntroduction() {
	ctx := s.T().Context()
	f := s.newSignalMetricFixture()
	// The introduction decides which alerts can be read.
	clear(f.h.invocation.metricSources)
	alerts := map[uuid.UUID]uuid.UUID{f.alertID: f.episodeID}
	order := []uuid.UUID{f.alertID}
	for range introductionListLimit {
		alertID := uuid.New()
		alerts[alertID] = uuid.New()
		order = append(order, alertID)
	}

	introduction := s.introduceAlerts(ctx, f, alerts, order)

	s.Require().Len(introduction.Situation.Observations, introductionListLimit)
	for _, observation := range introduction.Situation.Observations {
		s.NotEqual(f.alertID.String(), observation.Ref, "the earliest attached alert is left out")
	}
	f.expectAlert(f.reader)
	var started []rez.StartProviderReadParams
	f.h.providerReads.EXPECT().StartProviderRead(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.StartProviderReadParams) (*ent.ProviderRead, int, error) {
			started = append(started, params)
			return &ent.ProviderRead{ID: uuid.New()}, 1, nil
		})
	f.h.providerReads.EXPECT().FinishProviderRead(mock.Anything, mock.Anything).Return(nil)

	var result rezai.ReadSignalMetricToolResult
	s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), f.args("", ""), &result)

	s.Equal(f.alertID.String(), result.SignalRef, "the alert's episode is read")
	s.Require().Len(started, 1)
	s.Equal(&f.alertID, started[0].SubjectEntityID, "the read is recorded against the alert")
}

func (s *AiRuntimeSuite) TestSignalMetricNotOfferedWithoutReadableAlerts() {
	ctx := s.T().Context()
	f := s.newSignalMetricFixture()
	clear(f.h.invocation.metricSources)

	introduction := s.introduceAlerts(ctx, f, nil, nil)

	s.Require().NotNil(introduction.Situation)
	for _, tool := range f.h.invocation.makeTools() {
		s.NotEqual(rezai.ReadSignalMetricTool.Name(), tool.Name(), "a situation without a readable alert has no metric to read")
	}
}

func (s *AiRuntimeSuite) TestSignalMetricFailuresAreRecordedReads() {
	ctx := s.T().Context()
	for name, tc := range map[string]struct {
		readErr error
		refusal string
	}{
		"a response over 5 MB": {readErr: fmt.Errorf("query metric range: %w", integrations.ErrResponseTooLarge), refusal: "shorter range"},
		"a timeout":            {readErr: errors.New("query metric range: provider-diagnostic-marker"), refusal: "read failed"},
	} {
		readErr := tc.readErr
		s.Run(name, func() {
			f := s.newSignalMetricFixture()
			f.reader.readErr = readErr
			f.expectAlert(f.reader)
			_, finished := (&providerReadFixture{h: f.h}).expectRecorded(1)

			for range 2 {
				var result map[string]any
				s.runInvestigationToolResult(ctx, f.h, rezai.ReadSignalMetricTool.Name(), f.args("", ""), &result)
				s.requireErrorResult(result, tc.refusal)
				s.NotContains(result["error"], "provider-diagnostic-marker")
			}

			s.Len(f.reader.queried(), 1, "a rejected alert is not read again in the turn")
			f.h.providerReads.AssertNumberOfCalls(s.T(), "StartProviderRead", 1)
			s.Require().Len(*finished, 1)
			s.Equal(readErr.Error(), (*finished)[0].Error)
			var record rezai.ProviderReadRecord
			s.Require().NoError(json.Unmarshal((*finished)[0].Read, &record))
			s.Equal(testAlertExpression, record.Query, "a failed read records the query and range it ran")
			s.False(record.Start.IsZero())
			s.Equal("prometheus", record.DataSource, "and the data source and link, like any other read")
			s.Equal("https://example.com/explore", record.SourceURL)
		})
	}
}
