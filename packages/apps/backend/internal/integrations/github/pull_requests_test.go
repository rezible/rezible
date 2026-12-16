package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-github/v88/github"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/internal/db"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

var (
	mainSha = strings.Repeat("a", 40)
	headSha = strings.Repeat("b", 40)
)

// newStubInstallations returns installations that find one installation of account 1001, and that installation.
func newStubInstallations(t *testing.T) (*mocks.MockIntegrationService, *ent.Integration) {
	config, encodeErr := json.Marshal(InstallationConfig{Org: "Acme", AccountID: 1001, InstallationID: 5})
	require.NoError(t, encodeErr)
	intg := &ent.Integration{
		ID:                      uuid.New(),
		AuthorizationID:         uuid.New(),
		TenantID:                1,
		Provider:                ProviderName,
		Name:                    integrationName,
		ProviderInstallationRef: "1001",
		InstallationConfig:      config,
	}
	installations := mocks.NewMockIntegrationService(t)
	installations.EXPECT().LookupInstallation(mock.Anything, mock.Anything).Return(intg, nil).Maybe()
	installations.EXPECT().ListInstallations(mock.Anything).Return([]*ent.Integration{intg}, nil).Maybe()
	return installations, intg
}

// stubStatus is a route's failure status.
type stubStatus int

// stubText is a route's plain-text body.
type stubText string

// stubGitHub serves the API routes the integration calls, for repository 42, Acme/Checkout. A route's body is
// either the response, or a func() any computing it on each request.
func stubGitHub(t *testing.T, routes map[string]any) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, found := routes[r.URL.Path]
		if !found {
			http.NotFound(w, r)
			return
		}
		if compute, computed := body.(func() any); computed {
			body = compute()
		}
		if status, failed := body.(stubStatus); failed {
			http.Error(w, http.StatusText(int(status)), int(status))
			return
		}
		if text, isText := body.(stubText); isText {
			_, writeErr := w.Write([]byte(text))
			require.NoError(t, writeErr)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func stubbedIntegration(t *testing.T, server *httptest.Server, events rez.ProviderEventPipelineService, installations rez.IntegrationInstallationLookup) *Integration {
	i := &Integration{events: events, installations: installations}
	i.cfg.App.AppID = 1
	i.cfg.App.PrivateKeyPEM = "stub"
	i.newClient = func(ii *InstalledIntegration, authorize authorizeRequest) (*githubClient, error) {
		httpClient := &http.Client{Transport: withAuthorization(server.Client().Transport, authorize)}
		client, clientErr := github.NewClient(
			github.WithHTTPClient(httpClient),
			github.WithURLs(github.Ptr(server.URL+"/"), nil),
		)
		require.NoError(t, clientErr)
		return &githubClient{ii: ii, client: client}, nil
	}
	return i
}

var stubRepository = map[string]any{
	"id": 42, "name": "Checkout", "full_name": "Acme/Checkout", "default_branch": "main",
	"html_url": "https://github.com/Acme/Checkout", "owner": map[string]any{"login": "Acme"},
}

// PullRequestsSuite runs pull request work against stubbed installations and a fake GitHub.
type PullRequestsSuite struct {
	test.Suite
}

func TestPullRequestsSuite(t *testing.T) {
	suite.Run(t, &PullRequestsSuite{Suite: test.NewSuite()})
}

func (s *PullRequestsSuite) TestPullRequestWebhookSchedulesReconcile() {
	installations, intg := newStubInstallations(s.T())
	jobs := mocks.NewMockJobService(s.T())
	var scheduled []reconcilePullRequestArgs
	jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			tenantID, hasTenant := execution.GetContext(ctx).TenantID()
			s.Require().True(hasTenant)
			s.Require().Equal(intg.TenantID, tenantID)
			reconcile := args.(reconcilePullRequestArgs)
			s.Require().Equal(reconcile.DeliveredAt.Add(pullRequestDebounce), opts.ScheduledAt, "a debounce after its delivery")
			s.Require().True(opts.UniqueOpts.ByArgs)
			scheduled = append(scheduled, reconcile)
			return &rivertype.JobInsertResult{}, nil
		})
	handler := newWebhookHandler("secret", nil, installations, nil, jobs)
	deliver := func(action string, installationID int64) int {
		body := fmt.Sprintf(`{"action":%q,"number":7,"installation":{"id":%d},"repository":{"id":42,"full_name":"Acme/Checkout","owner":{"id":1001}}}`, action, installationID)
		return deliverWebhook(handler, sourcePullEvent, body)
	}

	for _, action := range reconciledPullRequestActions {
		s.Require().Equal(http.StatusOK, deliver(action, 5), action)
	}
	s.Require().Equal(http.StatusOK, deliver("labeled", 5))
	s.Require().Equal(http.StatusNotFound, deliver("opened", 6), "another GitHub installation of the organization")

	s.Require().Len(scheduled, len(reconciledPullRequestActions), "a label changes nothing a proposal records")
	for _, args := range scheduled {
		expected := reconcilePullRequestArgs{
			Grant:                integrations.GrantRefOf(intg),
			GithubInstallationID: 5,
			RepositoryID:         42,
			Number:               7,
			DeliveredAt:          args.DeliveredAt,
		}
		s.Require().Equal(expected, args)
	}
}

// deliverWebhook delivers the signed event to the handler and returns the response status.
func deliverWebhook(handler http.Handler, event string, body string) int {
	mac := hmac.New(sha256.New, []byte("secret"))
	mac.Write([]byte(body))
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	request.Header.Set("X-GitHub-Event", event)
	request.Header.Set("X-GitHub-Delivery", uuid.NewString())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Code
}

// stubPullRequest is pull request 7 of Acme/Checkout from base to head.
func stubPullRequest(title, base, head string) map[string]any {
	return map[string]any{
		"number": 7, "state": "open", "title": title, "html_url": "https://github.com/Acme/Checkout/pull/7",
		"base": map[string]any{"ref": "main", "sha": base}, "head": map[string]any{"ref": "timeout", "sha": head},
		"user": map[string]any{"login": "octocat"}, "changed_files": 1,
	}
}

// recordedEvents records the provider events the reconciler ingests, in order.
type recordedEvents struct {
	mu     sync.Mutex
	events []rez.ProviderEvent
}

func (r *recordedEvents) pipeline(t *testing.T) *mocks.MockProviderEventPipelineService {
	events := mocks.NewMockProviderEventPipelineService(t)
	events.EXPECT().
		Ingest(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, event rez.ProviderEvent) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.events = append(r.events, event)
			return nil
		}).
		Maybe()
	return events
}

// reconcileJobOf is the reconcile job of pull request 7 of repository 42, queued under the installation's current
// authorization by GitHub installation 5.
func reconcileJobOf(intg *ent.Integration, id int64) *river.Job[reconcilePullRequestArgs] {
	args := reconcilePullRequestArgs{
		Grant:                integrations.GrantRefOf(intg),
		GithubInstallationID: 5,
		RepositoryID:         42,
		Number:               7,
		DeliveredAt:          time.Now(),
	}
	return &river.Job[reconcilePullRequestArgs]{JobRow: &rivertype.JobRow{ID: id, Kind: args.Kind()}, Args: args}
}

// normalize decodes the code change the ingested event normalizes to.
func normalize(t *testing.T, ingested rez.ProviderEvent) (*ent.NormalizedEvent, *projections.CodeChangeProposal) {
	normalized, processErr := EventProcessor{}.ProcessProviderEvent(t.Context(), ingested)
	require.NoError(t, processErr)
	require.Len(t, normalized, 1)
	decoded, decodeErr := projections.DecodeCodeChangeEvent(normalized[0])
	require.NoError(t, decodeErr)
	return normalized[0], decoded.Attributes.Proposal
}

func (s *PullRequestsSuite) TestReconcilePullRequestIngestsCurrentState() {
	server := stubGitHub(s.T(), map[string]any{
		"/repositories/42":             stubRepository,
		"/repos/Acme/Checkout/pulls/7": stubPullRequest("Raise checkout timeout", mainSha, headSha),
		"/repos/Acme/Checkout/compare/" + mainSha + "..." + headSha: map[string]any{
			"files": []map[string]any{{"filename": "api/timeout.go", "status": "modified", "patch": "@@ -1 +1 @@ secret diff"}},
		},
	})
	installations, intg := newStubInstallations(s.T())
	recorded := &recordedEvents{}
	i := stubbedIntegration(s.T(), server, recorded.pipeline(s.T()), installations)

	s.Require().NoError(i.reconcilePullRequest(s.T().Context(), reconcileJobOf(intg, 1)))

	s.Require().Len(recorded.events, 1)
	ingested := recorded.events[0]
	s.Require().Equal("1001", ingested.ProviderNamespace)
	s.Require().Equal(sourcePullRequestState, ingested.ProviderEventSource)
	s.Require().Equal(&intg.ID, ingested.IntegrationID)
	s.Require().NotContains(string(ingested.Attributes), "secret diff", "file patches are not kept")
	_, proposal := normalize(s.T(), ingested)
	s.Require().Equal([2]string{mainSha, headSha}, [2]string{proposal.BaseSha, proposal.HeadSha}, "the fetched state, not a webhook's")
	s.Require().Equal("api/timeout.go", proposal.ChangedFiles.Files[0].Path)
}

func (s *PullRequestsSuite) TestReconcilePullRequestFilesBelongToTheReadRevisions() {
	var mu sync.Mutex
	firstHead, pushedHead := headSha, strings.Repeat("c", 40)
	head := firstHead
	server := stubGitHub(s.T(), map[string]any{
		"/repositories/42": stubRepository,
		"/repos/Acme/Checkout/pulls/7": func() any {
			mu.Lock()
			defer mu.Unlock()
			read := stubPullRequest("Raise checkout timeout", mainSha, head)
			// Force-pushed once read.
			head = pushedHead
			return read
		},
		"/repos/Acme/Checkout/compare/" + mainSha + "..." + firstHead:  map[string]any{"files": []map[string]any{{"filename": "first.go", "status": "added"}}},
		"/repos/Acme/Checkout/compare/" + mainSha + "..." + pushedHead: map[string]any{"files": []map[string]any{{"filename": "pushed.go", "status": "added"}}},
	})
	installations, intg := newStubInstallations(s.T())
	recorded := &recordedEvents{}
	i := stubbedIntegration(s.T(), server, recorded.pipeline(s.T()), installations)

	s.Require().NoError(i.reconcilePullRequest(s.T().Context(), reconcileJobOf(intg, 1)))

	s.Require().Len(recorded.events, 1)
	_, proposal := normalize(s.T(), recorded.events[0])
	s.Require().Equal(firstHead, proposal.HeadSha)
	s.Require().Equal("first.go", proposal.ChangedFiles.Files[0].Path, "the files of the pair read, not of the head pushed since")
}

func (s *PullRequestsSuite) TestCompareRevisions() {
	commits := func(count int) []map[string]any {
		listed := make([]map[string]any, count)
		for index := range listed {
			listed[index] = map[string]any{"sha": fmt.Sprintf("C%039d", index)}
		}
		return listed
	}
	server := stubGitHub(s.T(), map[string]any{
		"/repositories/42":                         stubRepository,
		"/repos/Acme/Checkout/compare/base...head": map[string]any{"status": "ahead", "total_commits": 2, "commits": commits(2)},
		"/repos/Acme/Checkout/compare/base...far":  map[string]any{"status": "ahead", "total_commits": 300, "commits": commits(250)},
		"/repos/Acme/Checkout/compare/head...base": map[string]any{"status": "behind", "total_commits": 0, "commits": commits(0)},
		"/repos/Acme/Checkout/compare/base...busy": stubStatus(http.StatusBadGateway),
	})
	installations, intg := newStubInstallations(s.T())
	ii, iiErr := stubbedIntegration(s.T(), server, nil, installations).newInstalledIntegration(intg)
	s.Require().NoError(iiErr)
	repository := rez.ProviderResourceRef{Provider: ProviderName, ProviderNamespace: "1001", ResourceRef: "42"}

	s.Require().True(ii.ReadsRepository(repository))
	s.Require().False(ii.ReadsRepository(rez.ProviderResourceRef{Provider: ProviderName, ProviderNamespace: "2002", ResourceRef: "42"}), "another account's repository")

	compare := func(base, head string) *integrations.RevisionComparison {
		comparison, compareErr := ii.CompareRevisions(s.T().Context(), integrations.CompareRevisionsParams{Repository: repository, Base: base, Head: head})
		s.Require().NoError(compareErr)
		return comparison
	}
	ahead := compare("base", "head")
	s.Require().Equal(integrations.RevisionsAhead, ahead.Status)
	s.Require().Equal([]string{fmt.Sprintf("c%039d", 0), fmt.Sprintf("c%039d", 1)}, ahead.CommitShas, "lower-cased")
	s.Require().False(ahead.Truncated)
	s.Require().True(compare("base", "far").Truncated)
	s.Require().Equal(integrations.RevisionsBehind, compare("head", "base").Status)

	failure := func(base, head string) error {
		_, compareErr := ii.CompareRevisions(s.T().Context(), integrations.CompareRevisionsParams{Repository: repository, Base: base, Head: head})
		s.Require().Error(compareErr)
		return compareErr
	}
	s.Require().ErrorIs(failure("base", "unknown"), integrations.ErrRevisionsUnavailable, "GitHub knows no such revision")
	s.Require().NotErrorIs(failure("base", "busy"), integrations.ErrRevisionsUnavailable, "a server error is retried")
}

// AuthorizationSuite runs pull request work against saved installations.
type AuthorizationSuite struct {
	test.Suite
}

func TestAuthorizationSuite(t *testing.T) {
	suite.Run(t, &AuthorizationSuite{Suite: test.NewSuite()})
}

func (s *AuthorizationSuite) installations(tdb rez.Database) *db.IntegrationInstallationsService {
	installations, installationsErr := db.NewIntegrationInstallationsService(tdb)
	s.Require().NoError(installationsErr)
	return installations
}

// disconnect deletes the installation as disconnecting it does.
func (s *AuthorizationSuite) disconnect(ctx context.Context, tdb rez.Database, intg *ent.Integration) {
	s.Require().NoError(s.installations(tdb).DeleteInstallation(ctx, intg.ID, nil))
}

// install saves an installation of the organization by GitHub installation 5.
func (s *AuthorizationSuite) install(ctx context.Context, tdb rez.Database, accountID int64) *ent.Integration {
	config, encodeErr := json.Marshal(InstallationConfig{Org: "Acme", AccountID: accountID, InstallationID: 5})
	s.Require().NoError(encodeErr)
	ref := strconv.FormatInt(accountID, 10)
	create := tdb.Client(ctx).Integration.Create().
		SetProvider(ProviderName).
		SetName(integrationName).
		SetDisplayName("Acme").
		SetProviderInstallationRef(ref).
		SetExclusiveTargetRef(ref).
		SetInstallationConfig(config)
	intg, createErr := create.Save(ctx)
	s.Require().NoError(createErr)
	return intg
}

// countingGitHub serves pull request 7 of repository 42 and counts the requests it receives.
func (s *AuthorizationSuite) countingGitHub(requests *atomic.Int32) *httptest.Server {
	counted := func(body any) func() any {
		return func() any {
			requests.Add(1)
			return body
		}
	}
	return stubGitHub(s.T(), map[string]any{
		"/repositories/42":                                          counted(stubRepository),
		"/repos/Acme/Checkout/pulls/7":                              counted(stubPullRequest("Raise checkout timeout", mainSha, headSha)),
		"/repos/Acme/Checkout/compare/" + mainSha + "..." + headSha: counted(map[string]any{"files": []map[string]any{}}),
	})
}

func (s *AuthorizationSuite) requireCancelled(reconcileErr error) {
	var cancelled *rivertype.JobCancelError
	s.Require().ErrorAs(reconcileErr, &cancelled)
}

func (s *AuthorizationSuite) TestDeletingOneOrganizationStopsOnlyItsWork() {
	ctx, tdb := s.SetupTestDatabase()
	var requests atomic.Int32
	recorded := &recordedEvents{}
	i := stubbedIntegration(s.T(), s.countingGitHub(&requests), recorded.pipeline(s.T()), s.installations(tdb))
	first := s.install(ctx, tdb, rand.Int64())
	second := s.install(ctx, tdb, rand.Int64())
	firstJob, secondJob := reconcileJobOf(first, 1), reconcileJobOf(second, 2)

	s.Require().NoError(i.reconcilePullRequest(ctx, firstJob), "renewing the installation token keeps the authorization")
	s.disconnect(ctx, tdb, first)
	requests.Store(0)

	s.requireCancelled(i.reconcilePullRequest(ctx, firstJob))
	s.Zero(requests.Load())
	s.Require().NoError(i.reconcilePullRequest(ctx, secondJob))
	s.Equal(int32(3), requests.Load())
}

func (s *AuthorizationSuite) TestSettingUpAgainStopsEarlierWork() {
	ctx, tdb := s.SetupTestDatabase()
	var requests atomic.Int32
	i := stubbedIntegration(s.T(), s.countingGitHub(&requests), nil, s.installations(tdb))
	accountID := rand.Int64()

	disconnected := s.install(ctx, tdb, accountID)
	queued := reconcileJobOf(disconnected, 1)
	s.disconnect(ctx, tdb, disconnected)
	reconnected := s.install(ctx, tdb, accountID)
	s.requireCancelled(i.reconcilePullRequest(ctx, queued))

	queued = reconcileJobOf(reconnected, 2)
	reauthorize := tdb.Client(ctx).Integration.UpdateOneID(reconnected.ID).
		SetAuthorizationID(uuid.New())
	s.Require().NoError(reauthorize.Exec(ctx))
	s.requireCancelled(i.reconcilePullRequest(ctx, queued))

	s.Zero(requests.Load())
}

func (s *AuthorizationSuite) TestWorkStopsBetweenRequestsWhenTheInstallationIsDeleted() {
	ctx, tdb := s.SetupTestDatabase()
	intg := s.install(ctx, tdb, rand.Int64())
	var requests atomic.Int32
	server := stubGitHub(s.T(), map[string]any{
		"/repositories/42": func() any {
			requests.Add(1)
			s.disconnect(ctx, tdb, intg)
			return stubRepository
		},
		"/repos/Acme/Checkout/pulls/7": func() any {
			requests.Add(1)
			return stubPullRequest("Raise checkout timeout", mainSha, headSha)
		},
	})
	i := stubbedIntegration(s.T(), server, nil, s.installations(tdb))

	s.requireCancelled(i.reconcilePullRequest(ctx, reconcileJobOf(intg, 1)))
	s.Equal(int32(1), requests.Load(), "no request after the installation is deleted")
}
