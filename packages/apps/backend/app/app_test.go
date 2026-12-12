package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/firebase/genkit/go/ai"
	"github.com/google/go-github/v84/github"
	"github.com/jackc/pgx/v5"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"github.com/samber/do/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/internal/genkit"
	internalhttp "github.com/rezible/rezible/internal/http"
	"github.com/rezible/rezible/internal/postgres"
	"github.com/rezible/rezible/internal/postgres/migrations"
	"github.com/rezible/rezible/internal/watermill"
	"github.com/rezible/rezible/pkg/messages"
	oapi "github.com/rezible/rezible/pkg/openapi"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
)

// Waits return as soon as their condition holds; this only bounds failures.
const appWaitTimeout = 30 * time.Second

type BackendSuite struct {
	test.Suite
}

func TestBackendSuite(t *testing.T) {
	suite.Run(t, &BackendSuite{Suite: test.NewSuite()})
}

type appTestOptions struct {
	ModelAction ai.ModelActionFunc[any]
	// DebugMode runs the application in debug mode, which makes the demo integration available.
	DebugMode bool
	// Evaluation prepares the application for agent evaluation scenarios, as the evals command does.
	Evaluation bool
	// Integrations are registered beside the application's own, for stubbed providers.
	Integrations []rez.IntegrationDefinition
}

type appHarness struct {
	suite *BackendSuite
	app   *Application
	// clock is the application's clock. It starts at real time and only moves forward, so jobs scheduled
	// from it run when Settle makes them available rather than on their own.
	clock     *test.Clock
	database  rez.Database
	pool      *postgres.ConnectionPool
	jobs      *river.Client[pgx.Tx]
	api       *oapi.TestAPI
	cookie    rez.AppAuthSessionCookie
	transport *poisonRecordingTransport
}

// poisonRecordingTransport records the messages sent to the poison topic, which a handler's message reaches when
// it still fails after its retries. The poison queue publishes before the message is acked, so a poisoned
// message is recorded before its event leaves the outbox.
type poisonRecordingTransport struct {
	messages.Transport
	topic string

	mu       sync.Mutex
	poisoned []string
}

func (t *poisonRecordingTransport) Publisher() message.Publisher {
	return poisonRecordingPublisher{Publisher: t.Transport.Publisher(), transport: t}
}

func (t *poisonRecordingTransport) Poisoned() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.poisoned)
}

type poisonRecordingPublisher struct {
	message.Publisher
	transport *poisonRecordingTransport
}

func (p poisonRecordingPublisher) Publish(topic string, msgs ...*message.Message) error {
	if publishErr := p.Publisher.Publish(topic, msgs...); publishErr != nil || topic != p.transport.topic {
		return publishErr
	}
	p.transport.mu.Lock()
	defer p.transport.mu.Unlock()
	for _, msg := range msgs {
		p.transport.poisoned = append(p.transport.poisoned, fmt.Sprintf("handler %s: %s",
			msg.Metadata.Get(middleware.PoisonedHandlerKey), msg.Metadata.Get(middleware.ReasonForPoisonedKey)))
	}
	return nil
}

func (s *BackendSuite) newAppHarness(options appTestOptions) *appHarness {
	t := s.T()
	t.Helper()

	modelAction := options.ModelAction
	var unexpectedModelCalls atomic.Int64
	if modelAction == nil {
		// Workers record unexpected calls; cleanup asserts only after they have stopped.
		modelAction = func(context.Context, *ai.ModelRequest, any, ai.ModelStreamCallback) (*ai.ModelResponse, error) {
			unexpectedModelCalls.Add(1)
			return nil, fmt.Errorf("unexpected model call in application test")
		}
	}

	// The injector owns services and the database. The harness owns the lifecycle goroutine.
	var app *Application
	var lifecycleDone <-chan error
	// The test's context is cancelled before its cleanups run. The application stops only when cleanup cancels
	// this one, after the final settle.
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))

	t.Cleanup(func() {
		cancel()
		stopCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
		defer stop()
		if lifecycleDone != nil {
			select {
			case lifecycleErr := <-lifecycleDone:
				assert.NoError(t, lifecycleErr, "stop application lifecycle")
			case <-stopCtx.Done():
				t.Errorf("application lifecycle did not stop: %v", stopCtx.Err())
				return
			}
		}
		assert.NoError(t, app.Shutdown(stopCtx), "release application resources")
		if options.ModelAction == nil {
			assert.Zero(t, unexpectedModelCalls.Load(), "application test must not call the model without an explicit ModelAction")
		}
	})

	// applicationTestModel is the default model application tests generate with.
	const applicationTestModel = "test/application"

	testClock := test.NewClock(time.Now())
	transport := &poisonRecordingTransport{
		Transport: watermill.NewGoChannelTransport(),
		topic:     s.Config().MessageQueue.Namespace + ":poison",
	}
	testProfile := do.Package(
		testDatabaseProfile,
		override(func(do.Injector) (rez.Clock, error) {
			return testClock, nil
		}),
		override(func(do.Injector) (rez.Config, error) {
			cfg := s.Config()
			cfg.AI.Models.Default = applicationTestModel
			cfg.App.DebugMode = options.DebugMode
			return cfg, nil
		}),
		override(func(i do.Injector) (*genkit.AiRuntime, error) {
			modelOptions := &ai.ModelOptions{
				Supports: &ai.ModelSupports{
					Tools:      true,
					Multiturn:  true,
					SystemRole: true,
				},
			}
			model := ai.NewModelAction(applicationTestModel, modelOptions, modelAction)
			runtime := genkit.NewAiRuntime(do.MustInvoke[rez.Config](i), model)
			return runtime, runtime.Init(ctx)
		}),
		overrideValue[messages.Transport](transport),
		noPeriodicJobsProfile,
	)
	if options.Evaluation {
		testProfile = do.Package(testProfile, agentEvaluationOverrides)
	}
	if len(options.Integrations) > 0 {
		testProfile = do.Package(testProfile, override(func(i do.Injector) ([]rez.IntegrationDefinition, error) {
			return append(integrationDefinitions(i), options.Integrations...), nil
		}))
	}
	app = NewApplication(testProfile)
	_, initErr := app.Init(ctx, false)
	s.Require().NoError(initErr, "initialize application")

	ready, done := app.startLifecycle(ctx)
	lifecycleDone = done

	startupCtx, stopStartup := context.WithTimeout(ctx, appWaitTimeout)
	defer stopStartup()

	select {
	case <-ready:
	case lifecycleErr := <-done:
		lifecycleDone = nil // The result has been consumed; cleanup must not wait again.
		t.Fatalf("application stopped before readiness: %v", lifecycleErr)
	case <-startupCtx.Done():
		t.Fatalf("application readiness timed out: %v", startupCtx.Err())
	}

	database, databaseErr := app.invoke[rez.Database]()
	s.Require().NoError(databaseErr, "resolve application database")

	pool, poolErr := app.invoke[*postgres.ConnectionPool]()
	s.Require().NoError(poolErr, "resolve application pool")

	// TODO: just invoke this?
	jobConfig := &river.Config{
		Schema: "river",
		Logger: slog.New(slog.DiscardHandler),
	}
	jobReader, jobReaderErr := river.NewClient(riverpgxv5.New(pool.Pool), jobConfig)
	s.Require().NoError(jobReaderErr, "create read-only River client")

	cookie, cookieErr := app.invoke[rez.AppAuthSessionCookie]()
	s.Require().NoError(cookieErr, "resolve application authentication")

	api, apiErr := app.invoke[oapiv1.API]()
	s.Require().NoError(apiErr, "resolve application v1 API")

	server, serverErr := app.invoke[*internalhttp.Server]()
	s.Require().NoError(serverErr, "resolve application HTTP server")

	httpBasePath := app.mustInvoke[rez.Config]().HttpServer.BasePath
	testAPI := oapiv1.NewTestAPI(t, api).WithHandler(server.Handler(), httpBasePath+oapiv1.VersionPrefix)
	ah := &appHarness{
		suite:     s,
		app:       app,
		clock:     testClock,
		database:  database,
		pool:      pool,
		jobs:      jobReader,
		cookie:    cookie,
		api:       testAPI,
		transport: transport,
	}
	// Registered last, so it runs before the lifecycle stops: work a passing test started finishes first.
	t.Cleanup(func() {
		if !t.Failed() {
			ah.Settle(ctx)
		}
	})
	return ah
}

func (ah *appHarness) Client(ctx context.Context) *ent.Client {
	return ah.database.Client(ctx)
}

func (ah *appHarness) NewIdentity(label string) (context.Context, test.Identity) {
	ah.suite.T().Helper()
	return ah.suite.NewIdentity(ah.database, label)
}

func (ah *appHarness) API(identity test.Identity) *oapi.TestAPI {
	t := ah.suite.T()
	t.Helper()
	recorder := httptest.NewRecorder()
	ah.cookie.Set(recorder, identity.Session)
	response := recorder.Result()
	defer response.Body.Close()
	return ah.api.WithCookies(response.Cookies()...)
}

func (ah *appHarness) await(ctx context.Context, label string, probe func(context.Context) (bool, string, error)) {
	t := ah.suite.T()
	t.Helper()
	waitCtx, cancel := context.WithTimeout(ctx, appWaitTimeout)
	defer cancel()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	diagnostic := "not yet probed"
	for {
		ready, nextDiagnostic, probeErr := probe(waitCtx)
		diagnostic = nextDiagnostic
		if waitCtx.Err() != nil {
			t.Fatalf("%s timed out: %s (%v)", label, diagnostic, waitCtx.Err())
		}
		ah.suite.Require().NoError(probeErr, "%s: %s", label, diagnostic)
		if ready {
			return
		}
		select {
		case <-ticker.C:
		case <-waitCtx.Done():
			t.Fatalf("%s timed out: %s", label, diagnostic)
		}
	}
}

// Settle makes the scheduled jobs due by the application clock available, then waits until no job is
// available, running, retryable or pending and every outbox event has been handled, with nothing new started
// between two probes. A test reads state only once the work it started has settled. Any job attempt that
// recorded an error, or any message poisoned after its handler's retries, fails the test.
func (ah *appHarness) Settle(ctx context.Context) {
	ah.suite.T().Helper()
	var previous settleProbe
	ah.await(ctx, "settle", func(waitCtx context.Context) (bool, string, error) {
		if promoteErr := ah.promoteDueJobs(waitCtx); promoteErr != nil {
			return false, "promote due jobs", promoteErr
		}
		probe, probeErr := ah.probeSettled(waitCtx)
		if probeErr != nil {
			return false, "probe background work", probeErr
		}
		if poisoned := ah.transport.Poisoned(); len(poisoned) > 0 {
			return false, strings.Join(poisoned, "; "), fmt.Errorf("a message handler failed after its retries")
		}
		if len(probe.failures) > 0 {
			return false, strings.Join(probe.failures, "; "), fmt.Errorf("a job attempt failed")
		}
		settled := probe.active == 0 && probe.outbox == 0 && probe.equal(previous)
		previous = probe
		return settled, fmt.Sprintf("active jobs=%d outbox events=%d", probe.active, probe.outbox), nil
	})
}

// settleProbe is what one probe saw. Two equal probes with nothing active saw no work start or finish between them.
type settleProbe struct {
	active      int
	outbox      int
	lastJobID   int64
	lastFinalAt time.Time
	failures    []string
}

func (p settleProbe) equal(other settleProbe) bool {
	return p.active == other.active && p.outbox == other.outbox && p.lastJobID == other.lastJobID &&
		p.lastFinalAt.Equal(other.lastFinalAt)
}

func (ah *appHarness) probeSettled(ctx context.Context) (settleProbe, error) {
	var probe settleProbe
	// The job query runs before the outbox count: a handler queues its jobs before its event leaves the outbox.
	jobsQuery := `SELECT
		count(*) FILTER (WHERE state IN ('available', 'running', 'retryable', 'pending')),
		coalesce(max(id), 0),
		coalesce(max(finalized_at), 'epoch'::timestamptz)
		FROM river.river_job`
	jobsRow := ah.pool.QueryRow(ctx, jobsQuery)
	if scanErr := jobsRow.Scan(&probe.active, &probe.lastJobID, &probe.lastFinalAt); scanErr != nil {
		return probe, fmt.Errorf("probe jobs: %w", scanErr)
	}
	failuresQuery := `SELECT id, kind, state, errors[cardinality(errors)]::text
		FROM river.river_job WHERE cardinality(errors) > 0 ORDER BY id`
	failureRows, failuresErr := ah.pool.Query(ctx, failuresQuery)
	if failuresErr != nil {
		return probe, fmt.Errorf("query failed jobs: %w", failuresErr)
	}
	defer failureRows.Close()
	for failureRows.Next() {
		var id int64
		var kind, state, lastError string
		if scanErr := failureRows.Scan(&id, &kind, &state, &lastError); scanErr != nil {
			return probe, fmt.Errorf("scan failed job: %w", scanErr)
		}
		probe.failures = append(probe.failures, fmt.Sprintf("job %d %s %s: %s", id, kind, state, lastError))
	}
	if rowsErr := failureRows.Err(); rowsErr != nil {
		return probe, fmt.Errorf("read failed jobs: %w", rowsErr)
	}
	outboxRow := ah.pool.QueryRow(ctx, "SELECT count(*) FROM "+migrations.OutboxTableName)
	if scanErr := outboxRow.Scan(&probe.outbox); scanErr != nil {
		return probe, fmt.Errorf("count outbox events: %w", scanErr)
	}
	return probe, nil
}

// promoteDueJobs makes available the scheduled jobs due by the application clock, which runs ahead of the
// database's once a test advances it.
func (ah *appHarness) promoteDueJobs(ctx context.Context) error {
	params := river.NewJobListParams().
		States(rivertype.JobStateScheduled).
		OrderBy(river.JobListOrderByID, river.SortOrderAsc).
		First(100)
	now := ah.clock.Now()
	for {
		page, listErr := ah.jobs.JobList(ctx, params)
		if listErr != nil {
			return fmt.Errorf("list scheduled jobs: %w", listErr)
		}
		for _, job := range page.Jobs {
			if job.ScheduledAt.After(now) {
				continue
			}
			if _, retryErr := ah.jobs.JobRetry(ctx, job.ID); retryErr != nil {
				return fmt.Errorf("make job %d available: %w", job.ID, retryErr)
			}
		}
		if len(page.Jobs) < 100 {
			return nil
		}
		params = params.After(page.LastCursor)
	}
}

// IngestNow processes and projects the provider event, then settles the work that queued.
func (ah *appHarness) IngestNow(ctx context.Context, event rez.ProviderEvent) {
	ah.suite.T().Helper()
	ingester, ingesterErr := ah.app.invoke[rez.ProviderEventIngester]()
	ah.suite.Require().NoError(ingesterErr, "resolve provider event ingester")
	eventIDs, processErr := ingester.ProcessProviderEvent(ctx, event)
	ah.suite.Require().NoError(processErr, "process provider event %s", event.ProviderEventRef)
	for _, repeat := range eventIDs.Reobservations {
		ah.suite.Require().NoError(ingester.ReobserveNormalizedEvent(ctx, repeat.EventID, repeat.At))
	}

	for _, eventID := range eventIDs.NewEventIDs {
		ah.suite.Require().NoError(ingester.ProjectNormalizedEvent(ctx, eventID, false), "project normalized event %s", eventID)
	}
	ah.Settle(ctx)
}

// agentToken creates an agent access token for the identity through the session API.
func (ah *appHarness) agentToken(identity test.Identity) oapiv1.CreatedAgentAccessToken {
	ah.suite.T().Helper()
	create := ah.API(identity).Operation[oapiv1.CreateAgentAccessTokenRequest, oapiv1.CreateAgentAccessTokenResponse](oapiv1.CreateAgentAccessToken)
	var createRequest oapiv1.CreateAgentAccessTokenRequest
	createRequest.Body.Attributes = oapiv1.CreateAgentAccessTokenAttributes{Name: "agent", ExpiresAt: time.Now().Add(24 * time.Hour)}
	return create.Call(ah.suite.T().Context(), createRequest).Body.Data
}

// bearerTransport sends every request with the agent access token.
type bearerTransport struct {
	secret string
}

func (t bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+t.secret)
	return http.DefaultTransport.RoundTrip(request)
}

// agentEndpoints serves the application over HTTP, for clients that call it as coding agents do.
type agentEndpoints struct {
	ah     *appHarness
	server *httptest.Server
	base   string
}

func (ah *appHarness) agentEndpoints() *agentEndpoints {
	server, serverErr := ah.app.invoke[*internalhttp.Server]()
	ah.suite.Require().NoError(serverErr)
	served := httptest.NewServer(server.Handler())
	ah.suite.T().Cleanup(served.Close)
	return &agentEndpoints{ah: ah, server: served, base: served.URL + ah.app.mustInvoke[rez.Config]().HttpServer.BasePath}
}

// get requests the path with the token and returns the response status.
func (e *agentEndpoints) get(ctx context.Context, secret, path string) int {
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, e.base+path, nil)
	e.ah.suite.Require().NoError(requestErr)
	client := &http.Client{Transport: bearerTransport{secret: secret}}
	response, responseErr := client.Do(request)
	e.ah.suite.Require().NoError(responseErr)
	defer response.Body.Close()
	return response.StatusCode
}

// callTool calls the MCP tool as a coding agent with the token would.
func (e *agentEndpoints) callTool(ctx context.Context, secret, tool string, arguments any) (*sdkmcp.CallToolResult, error) {
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "app-test-agent", Version: "1"}, nil)
	transport := &sdkmcp.StreamableClientTransport{
		Endpoint:   e.base + "/mcp",
		HTTPClient: &http.Client{Transport: bearerTransport{secret: secret}},
		MaxRetries: -1,
	}
	session, connectErr := client.Connect(ctx, transport, nil)
	if connectErr != nil {
		return nil, connectErr
	}
	defer session.Close()
	return session.CallTool(ctx, &sdkmcp.CallToolParams{Name: tool, Arguments: arguments})
}

// taggedIntroduction decodes the introduction a user message of the request wraps in the tag; nil for a request
// without one, such as another agent's turn.
func taggedIntroduction[T any](request *ai.ModelRequest, tag string) (*T, error) {
	open, closing := "<"+tag+">", "</"+tag+">"
	for _, message := range request.Messages {
		if message.Role != ai.RoleUser {
			continue
		}
		text := message.Text()
		start, end := strings.Index(text, open), strings.Index(text, closing)
		if start < 0 || end < start {
			continue
		}
		var decoded T
		if decodeErr := json.Unmarshal([]byte(text[start+len(open):end]), &decoded); decodeErr != nil {
			return nil, fmt.Errorf("decode the %s introduction: %w", tag, decodeErr)
		}
		return &decoded, nil
	}
	return nil, nil
}

// stubIntegration is the definition of a stub provider registered beside the application's own. A test embeds it
// and supplies GetInstalledIntegration.
type stubIntegration struct {
	name         string
	displayName  string
	capabilities []string
}

func (i stubIntegration) Name() string                                         { return i.name }
func (i stubIntegration) Provider() string                                     { return i.name }
func (i stubIntegration) DisplayName() string                                  { return i.displayName }
func (i stubIntegration) Description() string                                  { return "Scripted provider." }
func (i stubIntegration) Capabilities() []string                               { return i.capabilities }
func (i stubIntegration) IsAvailable() (bool, error)                           { return true, nil }
func (i stubIntegration) MaxInstalls() *int                                    { return nil }
func (i stubIntegration) OAuthInstallRequired() bool                           { return false }
func (i stubIntegration) InstallationLinks() []rez.IntegrationInstallationLink { return nil }
func (i stubIntegration) ValidateUserSettings([]byte) error                    { return nil }
func (i stubIntegration) ValidateInstallationConfig([]byte) (rez.IntegrationInstallationConfig, error) {
	return nil, nil
}

// pullRequestState is the fetched state of a pull request against acme/monorepo's main branch.
type pullRequestState struct {
	Number int
	Title  string
	// MergedAt is when the pull request merged; zero while it is open.
	MergedAt time.Time
	Files    []string
}

// ingestPullRequest ingests the pull request's fetched state from the forge installation with the namespace.
func (ah *appHarness) ingestPullRequest(ctx context.Context, namespace string, state pullRequestState) {
	ah.suite.T().Helper()
	pullRequest := &github.PullRequest{
		Number:       new(state.Number),
		Title:        new(state.Title),
		State:        new("open"),
		Merged:       new(false),
		Base:         &github.PullRequestBranch{Ref: new("main"), SHA: new(fmt.Sprintf("%040x", 0xba5e00+state.Number))},
		Head:         &github.PullRequestBranch{Ref: new(fmt.Sprintf("change-%d", state.Number)), SHA: new(fmt.Sprintf("%040x", 0xbeef00+state.Number))},
		User:         &github.User{Login: new("dev")},
		HTMLURL:      new(fmt.Sprintf("https://github.com/acme/monorepo/pull/%d", state.Number)),
		ChangedFiles: new(len(state.Files)),
	}
	eventRef := fmt.Sprintf("pr-%d-open", state.Number)
	if !state.MergedAt.IsZero() {
		pullRequest.State = new("closed")
		pullRequest.Merged = new(true)
		pullRequest.MergedAt = &github.Timestamp{Time: state.MergedAt}
		pullRequest.MergeCommitSHA = new(fmt.Sprintf("%040x", 0xabc000+state.Number))
		eventRef = fmt.Sprintf("pr-%d-merged", state.Number)
	}
	files := make([]map[string]any, len(state.Files))
	for index, file := range state.Files {
		files[index] = map[string]any{"filename": file, "status": "modified", "additions": 1, "deletions": 1}
	}
	payload := map[string]any{
		"repository": &github.Repository{
			ID:            new(int64(4242)),
			Name:          new("monorepo"),
			FullName:      new("acme/monorepo"),
			DefaultBranch: new("main"),
			HTMLURL:       new("https://github.com/acme/monorepo"),
			Owner:         &github.User{Login: new("acme")},
		},
		"pull_request": pullRequest,
		"files":        files,
		"fetched_at":   ah.clock.Now(),
	}
	attributes, encodeErr := json.Marshal(payload)
	ah.suite.Require().NoError(encodeErr)
	ah.IngestNow(ctx, rez.ProviderEvent{
		Provider:            "github",
		ProviderNamespace:   namespace,
		ProviderEventSource: "pull_request_state",
		ProviderEventRef:    eventRef,
		ReceivedAt:          ah.clock.Now(),
		Attributes:          attributes,
	})
}
