package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v88/github"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test/mocks"
)

var (
	mainSha = strings.Repeat("a", 40)
	headSha = strings.Repeat("b", 40)
)

// stubInstallations finds one installation of account 1001.
type stubInstallations struct {
	intg *ent.Integration
}

func (l stubInstallations) LookupInstallation(context.Context, predicate.Integration) (*ent.Integration, error) {
	return l.intg, nil
}

func (l stubInstallations) ListInstallations(context.Context, ...predicate.Integration) ([]*ent.Integration, error) {
	return []*ent.Integration{l.intg}, nil
}

func newStubInstallations(t *testing.T) stubInstallations {
	config, encodeErr := json.Marshal(InstallationConfig{Org: "Acme", AccountID: 1001, InstallationID: 5})
	require.NoError(t, encodeErr)
	return stubInstallations{intg: &ent.Integration{ID: uuid.New(), TenantID: 1, Name: integrationName, InstallationConfig: config}}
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
	i.newClient = func(ii *InstalledIntegration) (*githubClient, error) {
		client, clientErr := github.NewClient(
			github.WithHTTPClient(server.Client()),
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

func TestPullRequestWebhookSchedulesReconcile(t *testing.T) {
	installations := newStubInstallations(t)
	jobs := mocks.NewMockJobService(t)
	var scheduled []reconcilePullRequestArgs
	jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
			tenantID, hasTenant := execution.GetContext(ctx).TenantID()
			require.True(t, hasTenant)
			require.Equal(t, installations.intg.TenantID, tenantID)
			reconcile := args.(reconcilePullRequestArgs)
			require.Equal(t, reconcile.DeliveredAt.Add(pullRequestDebounce), opts.ScheduledAt, "a debounce after its delivery")
			require.True(t, opts.UniqueOpts.ByArgs)
			scheduled = append(scheduled, reconcile)
			return &rivertype.JobInsertResult{}, nil
		})
	handler := newWebhookHandler("secret", nil, installations, jobs)
	deliver := func(action string) int {
		body := fmt.Sprintf(`{"action":%q,"number":7,"repository":{"id":42,"full_name":"Acme/Checkout","owner":{"id":1001}}}`, action)
		mac := hmac.New(sha256.New, []byte("secret"))
		mac.Write([]byte(body))
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		request.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		request.Header.Set("X-GitHub-Event", sourcePullEvent)
		request.Header.Set("X-GitHub-Delivery", uuid.NewString())
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Code
	}

	for _, action := range reconciledPullRequestActions {
		require.Equal(t, http.StatusOK, deliver(action), action)
	}
	require.Equal(t, http.StatusOK, deliver("labeled"))

	require.Len(t, scheduled, len(reconciledPullRequestActions), "a label changes nothing a proposal records")
	for _, args := range scheduled {
		require.Equal(t, reconcilePullRequestArgs{IntegrationID: installations.intg.ID, RepositoryID: 42, Number: 7, DeliveredAt: args.DeliveredAt}, args)
	}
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

// reconcileJob is the reconcile job of pull request 7 of repository 42, inserted as the ID.
func reconcileJob(installations stubInstallations, id int64) *river.Job[reconcilePullRequestArgs] {
	args := reconcilePullRequestArgs{IntegrationID: installations.intg.ID, RepositoryID: 42, Number: 7, DeliveredAt: time.Now()}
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

func TestReconcilePullRequestIngestsCurrentState(t *testing.T) {
	server := stubGitHub(t, map[string]any{
		"/repositories/42":             stubRepository,
		"/repos/Acme/Checkout/pulls/7": stubPullRequest("Raise checkout timeout", mainSha, headSha),
		"/repos/Acme/Checkout/compare/" + mainSha + "..." + headSha: map[string]any{
			"files": []map[string]any{{"filename": "api/timeout.go", "status": "modified", "patch": "@@ -1 +1 @@ secret diff"}},
		},
	})
	installations := newStubInstallations(t)
	recorded := &recordedEvents{}
	i := stubbedIntegration(t, server, recorded.pipeline(t), installations)

	require.NoError(t, i.reconcilePullRequest(t.Context(), reconcileJob(installations, 1)))

	require.Len(t, recorded.events, 1)
	ingested := recorded.events[0]
	require.Equal(t, "1001", ingested.ProviderNamespace)
	require.Equal(t, sourcePullRequestState, ingested.ProviderEventSource)
	require.Equal(t, &installations.intg.ID, ingested.IntegrationID)
	require.NotContains(t, string(ingested.Attributes), "secret diff", "file patches are not kept")
	_, proposal := normalize(t, ingested)
	require.Equal(t, [2]string{mainSha, headSha}, [2]string{proposal.BaseSha, proposal.HeadSha}, "the fetched state, not a webhook's")
	require.Equal(t, "api/timeout.go", proposal.ChangedFiles.Files[0].Path)
}

func TestReconcilePullRequestFilesBelongToTheReadRevisions(t *testing.T) {
	var mu sync.Mutex
	firstHead, pushedHead := headSha, strings.Repeat("c", 40)
	head := firstHead
	server := stubGitHub(t, map[string]any{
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
	installations := newStubInstallations(t)
	recorded := &recordedEvents{}
	i := stubbedIntegration(t, server, recorded.pipeline(t), installations)

	require.NoError(t, i.reconcilePullRequest(t.Context(), reconcileJob(installations, 1)))

	require.Len(t, recorded.events, 1)
	_, proposal := normalize(t, recorded.events[0])
	require.Equal(t, firstHead, proposal.HeadSha)
	require.Equal(t, "first.go", proposal.ChangedFiles.Files[0].Path, "the files of the pair read, not of the head pushed since")
}

func TestCompareRevisions(t *testing.T) {
	commits := func(count int) []map[string]any {
		listed := make([]map[string]any, count)
		for index := range listed {
			listed[index] = map[string]any{"sha": fmt.Sprintf("C%039d", index)}
		}
		return listed
	}
	server := stubGitHub(t, map[string]any{
		"/repositories/42":                         stubRepository,
		"/repos/Acme/Checkout/compare/base...head": map[string]any{"status": "ahead", "total_commits": 2, "commits": commits(2)},
		"/repos/Acme/Checkout/compare/base...far":  map[string]any{"status": "ahead", "total_commits": 300, "commits": commits(250)},
		"/repos/Acme/Checkout/compare/head...base": map[string]any{"status": "behind", "total_commits": 0, "commits": commits(0)},
		"/repos/Acme/Checkout/compare/base...busy": stubStatus(http.StatusBadGateway),
	})
	installations := newStubInstallations(t)
	ii, iiErr := stubbedIntegration(t, server, nil, installations).newInstalledIntegration(installations.intg)
	require.NoError(t, iiErr)
	repository := rez.ProviderResourceRef{Provider: ProviderName, ProviderNamespace: "1001", ResourceRef: "42"}

	require.True(t, ii.ReadsRepository(repository))
	require.False(t, ii.ReadsRepository(rez.ProviderResourceRef{Provider: ProviderName, ProviderNamespace: "2002", ResourceRef: "42"}), "another account's repository")

	compare := func(base, head string) *integrations.RevisionComparison {
		comparison, compareErr := ii.CompareRevisions(t.Context(), integrations.CompareRevisionsParams{Repository: repository, Base: base, Head: head})
		require.NoError(t, compareErr)
		return comparison
	}
	ahead := compare("base", "head")
	require.Equal(t, integrations.RevisionsAhead, ahead.Status)
	require.Equal(t, []string{fmt.Sprintf("c%039d", 0), fmt.Sprintf("c%039d", 1)}, ahead.CommitShas, "lower-cased")
	require.False(t, ahead.Truncated)
	require.True(t, compare("base", "far").Truncated)
	require.Equal(t, integrations.RevisionsBehind, compare("head", "base").Status)

	failure := func(base, head string) error {
		_, compareErr := ii.CompareRevisions(t.Context(), integrations.CompareRevisionsParams{Repository: repository, Base: base, Head: head})
		require.Error(t, compareErr)
		return compareErr
	}
	require.ErrorIs(t, failure("base", "unknown"), integrations.ErrRevisionsUnavailable, "GitHub knows no such revision")
	require.NotErrorIs(t, failure("base", "busy"), integrations.ErrRevisionsUnavailable, "a server error is retried")
}
