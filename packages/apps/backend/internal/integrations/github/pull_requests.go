package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v88/github"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
)

const (
	// sourcePullRequestState is a pull request's state as fetched from GitHub, which the reconciler ingests.
	sourcePullRequestState = "pull_request_state"
	// pullRequestDebounce is how long after a pull request webhook its state is fetched, so a burst of webhooks
	// fetches it once.
	pullRequestDebounce = 10 * time.Second
	// maxPullRequestFiles is how many of a pull request's changed files are recorded: GitHub lists at most 300 of a
	// comparison's files and does not say how many more there are.
	maxPullRequestFiles = 300
)

// reconciledPullRequestActions are the pull request webhook actions that can change what a proposal records.
var reconciledPullRequestActions = []string{"opened", "synchronize", "reopened", "ready_for_review", "converted_to_draft", "closed", "edited"}

// reconcilePullRequestArgs fetches a pull request's current state and ingests it, a debounce after one of its
// webhooks was delivered. Each delivery schedules its own job, and each job fetches the state as it is when it
// runs.
type reconcilePullRequestArgs struct {
	// Grant is the installation's authorization when the webhook was delivered. The job makes no request once the
	// installation has been set up again or deleted.
	Grant integrations.GrantRef `json:"grant" river:"unique"`
	// GithubInstallationID is the GitHub app installation that delivered the webhook.
	GithubInstallationID int64 `json:"github_installation_id" river:"unique"`
	RepositoryID         int64 `json:"repository_id" river:"unique"`
	Number               int   `json:"number" river:"unique"`
	// DeliveredAt makes each delivery's job its own; a redelivery at the same instant schedules none.
	DeliveredAt time.Time `json:"delivered_at" river:"unique"`
}

func (reconcilePullRequestArgs) Kind() string {
	return "github-reconcile-pull-request"
}

func (reconcilePullRequestArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

func (i *Integration) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorker(river.WorkFunc(i.reconcilePullRequest)),
	}
}

// authorizedInstallation returns the job's installation while it still runs under the job's authorization and GitHub
// app installation. Otherwise it returns an error that cancels the job.
func (i *Integration) authorizedInstallation(ctx context.Context, args reconcilePullRequestArgs) (*InstalledIntegration, error) {
	intg, resolveErr := integrations.ResolveGrant(ctx, i.installations, args.Grant)
	if resolveErr != nil {
		if errors.Is(resolveErr, integrations.ErrAuthorizationEnded) {
			return nil, river.JobCancel(resolveErr)
		}
		return nil, fmt.Errorf("resolve github installation grant: %w", resolveErr)
	}
	ii, iiErr := i.newInstalledIntegration(intg)
	if iiErr != nil {
		return nil, fmt.Errorf("integration installation: %w", iiErr)
	}
	if ii.config.InstallationID != args.GithubInstallationID {
		return nil, river.JobCancel(fmt.Errorf("%w: github installation changed", integrations.ErrAuthorizationEnded))
	}
	return ii, nil
}

// reconcilePullRequest fetches the pull request's current state and ingests it as a pull_request_state event,
// whatever order its webhooks arrived in. The authorization is checked again before each request.
func (i *Integration) reconcilePullRequest(ctx context.Context, job *river.Job[reconcilePullRequestArgs]) error {
	args := job.Args
	ii, authorizeErr := i.authorizedInstallation(ctx, args)
	if authorizeErr != nil {
		return authorizeErr
	}
	authorize := func(ctx context.Context) error {
		_, checkErr := i.authorizedInstallation(ctx, args)
		return checkErr
	}
	client, clientErr := i.newClient(ii, authorize)
	if clientErr != nil {
		return fmt.Errorf("github client: %w", clientErr)
	}
	payload, fetchErr := client.fetchPullRequestState(ctx, args.RepositoryID, args.Number)
	if fetchErr != nil {
		return fetchErr
	}
	body, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return fmt.Errorf("marshal pull request state: %w", marshalErr)
	}
	event := rez.ProviderEvent{
		Provider:            ProviderName,
		ProviderNamespace:   strconv.FormatInt(ii.config.AccountID, 10),
		ProviderEventSource: sourcePullRequestState,
		ProviderEventRef:    fmt.Sprintf("pull_request_state:%d:%d:%s", args.RepositoryID, args.Number, payload.FetchedAt.Format(time.RFC3339Nano)),
		Attributes:          body,
		ReceivedAt:          payload.FetchedAt,
		IntegrationID:       &ii.intg.ID,
	}
	if ingestErr := i.events.Ingest(ctx, event); ingestErr != nil {
		return fmt.Errorf("ingest pull request state: %w", ingestErr)
	}
	return nil
}

// pullRequestStatePayload is a pull request's state as fetched, with the files its base and head revisions
// change.
type pullRequestStatePayload struct {
	Repository  *github.Repository  `json:"repository"`
	PullRequest *github.PullRequest `json:"pull_request"`
	Files       []pullRequestFile   `json:"files"`
	// FilesTruncated is set when more files changed than Files lists.
	FilesTruncated bool `json:"files_truncated"`
	// FetchedAt is when the pull request was read, before its files: a later fetch states a later state.
	FetchedAt time.Time `json:"fetched_at"`
}

// pullRequestFile is a file a pull request changes, without its patch.
type pullRequestFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename,omitempty"`
	Status           string `json:"status"`
	Additions        int    `json:"additions"`
	Deletions        int    `json:"deletions"`
}

// fetchPullRequestState reads the pull request, then the files between the base and head revisions it read,
// comparing exactly those revisions, so the files belong to the pair even when the pull request is pushed to
// meanwhile.
func (c *githubClient) fetchPullRequestState(ctx context.Context, repositoryID int64, number int) (*pullRequestStatePayload, error) {
	repository, _, repositoryErr := c.client.Repositories.GetByID(ctx, repositoryID)
	if repositoryErr != nil {
		return nil, fmt.Errorf("get repository %d: %w", repositoryID, repositoryErr)
	}
	owner, name := repository.GetOwner().GetLogin(), repository.GetName()
	fetchedAt := time.Now().UTC()
	pullRequest, _, pullErr := c.client.PullRequests.Get(ctx, owner, name, number)
	if pullErr != nil {
		return nil, fmt.Errorf("get pull request %d: %w", number, pullErr)
	}
	base, head := pullRequest.GetBase().GetSHA(), pullRequest.GetHead().GetSHA()
	// The first page of a comparison lists its files; one commit keeps the page small.
	opts := &github.ListOptions{PerPage: 1}
	comparison, _, compareErr := c.client.Repositories.CompareCommits(ctx, owner, name, base, head, opts)
	if compareErr != nil {
		return nil, fmt.Errorf("pull request %d: compare %s...%s: %w", number, base, head, compareErr)
	}
	compared := comparison.Files[:min(len(comparison.Files), maxPullRequestFiles)]
	files := make([]pullRequestFile, len(compared))
	for index, file := range compared {
		files[index] = pullRequestFile{
			Filename:         file.GetFilename(),
			PreviousFilename: file.GetPreviousFilename(),
			Status:           file.GetStatus(),
			Additions:        file.GetAdditions(),
			Deletions:        file.GetDeletions(),
		}
	}
	return &pullRequestStatePayload{
		Repository:     repository,
		PullRequest:    pullRequest,
		Files:          files,
		FilesTruncated: len(compared) >= maxPullRequestFiles,
		FetchedAt:      fetchedAt,
	}, nil
}

// processPullRequestState normalizes a fetched pull request state into a code_change event stating its proposal.
func (p *eventProcessor) processPullRequestState() (ent.NormalizedEvents, error) {
	var payload pullRequestStatePayload
	if unmarshalErr := json.Unmarshal(p.event.Attributes, &payload); unmarshalErr != nil {
		return nil, fmt.Errorf("unmarshal pull request state: %w", unmarshalErr)
	}
	repository, pullRequest := payload.Repository, payload.PullRequest
	if repository == nil || repository.GetID() == 0 || pullRequest == nil {
		return nil, fmt.Errorf("pull request state missing repository or pull request")
	}
	baseRef := pullRequest.GetBase().GetRef()
	proposal := &projections.CodeChangeProposal{
		Kind:              projections.ProposalKindPullRequest,
		State:             projections.ProposalStateOpen,
		IsDraft:           pullRequest.GetDraft(),
		Number:            pullRequest.GetNumber(),
		Title:             pullRequest.GetTitle(),
		Author:            pullRequest.GetUser().GetLogin(),
		BaseRef:           baseRef,
		BaseSha:           strings.ToLower(pullRequest.GetBase().GetSHA()),
		HeadRef:           pullRequest.GetHead().GetRef(),
		HeadSha:           strings.ToLower(pullRequest.GetHead().GetSHA()),
		IntoDefaultBranch: baseRef != "" && baseRef == repository.GetDefaultBranch(),
		URL:               pullRequest.GetHTMLURL(),
		ChangedFiles:      p.changedFilesSummary(&payload),
	}
	switch {
	case pullRequest.GetMerged():
		mergedAt := pullRequest.GetMergedAt().Time
		proposal.State = projections.ProposalStateMerged
		proposal.MergeCommitSha = strings.ToLower(pullRequest.GetMergeCommitSHA())
		proposal.MergedAt = &mergedAt
		if mergedAt.IsZero() || proposal.MergeCommitSha == "" {
			return nil, fmt.Errorf("merged pull request missing merge time or merge commit")
		}
	case pullRequest.GetState() == "closed":
		proposal.State = projections.ProposalStateClosed
	}
	attrs := projections.CodeChangeEventAttributes{
		Repository:  p.repositoryObservation(repository.GetID(), repository.GetFullName(), repository.GetHTMLURL()),
		DisplayName: pullRequest.GetTitle(),
		Proposal:    proposal,
	}
	encodedAttrs, encodeErr := projections.EncodeAttributes(attrs)
	if encodeErr != nil {
		return nil, fmt.Errorf("encode pull request state attributes: %w", encodeErr)
	}
	result := &ent.NormalizedEvent{
		Provider:            ProviderName,
		ProviderNamespace:   p.event.ProviderNamespace,
		ProviderResourceRef: pullRequestResourceRef(repository.GetID(), pullRequest.GetNumber()),
		ProviderEventSource: p.event.ProviderEventSource,
		ProviderEventRef:    p.event.ProviderEventRef,
		Kind:                projections.KindCodeChange,
		OccurredAt:          p.event.ReceivedAt,
		ReceivedAt:          p.event.ReceivedAt,
		Attributes:          encodedAttrs,
	}
	return ent.NormalizedEvents{result}, nil
}

// pullRequestResourceRef is the change identity of a pull request's events and of the proposal they project.
func pullRequestResourceRef(repositoryID int64, number int) string {
	return fmt.Sprintf("change:%d:pr:%d", repositoryID, number)
}

// parsePullRequestResourceRef is the repository ID and number of a pull request's change identity, and whether
// the ref is exactly one.
func parsePullRequestResourceRef(ref string) (int64, int, bool) {
	var repositoryID int64
	var number int
	if _, scanErr := fmt.Sscanf(ref, "change:%d:pr:%d", &repositoryID, &number); scanErr != nil {
		return 0, 0, false
	}
	if repositoryID <= 0 || number <= 0 || pullRequestResourceRef(repositoryID, number) != ref {
		return 0, 0, false
	}
	return repositoryID, number, true
}

func (p *eventProcessor) changedFilesSummary(payload *pullRequestStatePayload) schematypes.ChangedFilesSummary {
	summary := schematypes.ChangedFilesSummary{
		Files:      make([]schematypes.ChangedFile, len(payload.Files)),
		TotalFiles: max(payload.PullRequest.GetChangedFiles(), len(payload.Files)),
		Truncated:  payload.FilesTruncated,
	}
	for index, file := range payload.Files {
		summary.Files[index] = schematypes.ChangedFile{
			Path:         file.Filename,
			PreviousPath: file.PreviousFilename,
			Status:       changedFileStatus(file.Status),
			Additions:    file.Additions,
			Deletions:    file.Deletions,
		}
	}
	if summary.TotalFiles > len(summary.Files) {
		summary.Truncated = true
	}
	return summary
}

// repositoryObservation is the repository with the ID, `owner/name` and page, in the event's account.
func (p *eventProcessor) repositoryObservation(id int64, fullName, htmlURL string) projections.EntityObservation {
	return projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          ProviderName,
			ProviderNamespace: p.event.ProviderNamespace,
			ResourceRef:       strconv.FormatInt(id, 10),
		},
		Category:          kne.CategoryCode,
		Kind:              "repository",
		DisplayName:       fullName,
		Properties:        map[string]any{"url": htmlURL},
		LinkingAttributes: projections.RepositoryLinkingAttributes(fullName),
	}
}
