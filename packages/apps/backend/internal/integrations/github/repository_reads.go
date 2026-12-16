package github

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/go-github/v88/github"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
)

var _ integrations.RepositoryReader = (*InstalledIntegration)(nil)

// ReadsRepository reports whether the repository alias is one of the installation account's repositories.
func (ii *InstalledIntegration) ReadsRepository(repository rez.ProviderResourceRef) bool {
	_, parseErr := strconv.ParseInt(repository.ResourceRef, 10, 64)
	return repository.Provider == ProviderName &&
		repository.ProviderNamespace == strconv.FormatInt(ii.config.AccountID, 10) &&
		parseErr == nil
}

// repositoryReader reads one of the installation's repositories.
type repositoryReader struct {
	client     *githubClient
	repository *github.Repository
}

// newRepositoryReader reads the repository, marking a lookup GitHub refuses for a reason retrying does not change
// with the sentinel.
func (ii *InstalledIntegration) newRepositoryReader(ctx context.Context, repository rez.ProviderResourceRef, sentinel error) (*repositoryReader, error) {
	if !ii.ReadsRepository(repository) {
		return nil, fmt.Errorf("%w: the repository is not the installation's", errs.ErrInvalidInput)
	}
	repositoryID, _ := strconv.ParseInt(repository.ResourceRef, 10, 64)
	client, clientErr := ii.integration.newClient(ii, nil)
	if clientErr != nil {
		return nil, fmt.Errorf("github client: %w", clientErr)
	}
	read, _, repositoryErr := client.client.Repositories.GetByID(ctx, repositoryID)
	if repositoryErr != nil {
		return nil, fmt.Errorf("get repository %d: %w", repositoryID, classifyRefusal(repositoryErr, sentinel))
	}
	return &repositoryReader{client: client, repository: read}, nil
}

func (r *repositoryReader) owner() string {
	return r.repository.GetOwner().GetLogin()
}

func (r *repositoryReader) name() string {
	return r.repository.GetName()
}

func (ii *InstalledIntegration) CompareRevisions(ctx context.Context, params integrations.CompareRevisionsParams) (*integrations.RevisionComparison, error) {
	reader, readerErr := ii.newRepositoryReader(ctx, params.Repository, integrations.ErrRevisionsUnavailable)
	if readerErr != nil {
		return nil, readerErr
	}
	return reader.compareRevisions(ctx, params.Base, params.Head)
}

// compareRevisions lists the commits reachable from head and not from base. GitHub lists at most
// integrations.MaxComparedCommits of them in one comparison.
func (r *repositoryReader) compareRevisions(ctx context.Context, base, head string) (*integrations.RevisionComparison, error) {
	opts := &github.ListOptions{PerPage: integrations.MaxComparedCommits}
	comparison, _, compareErr := r.client.client.Repositories.CompareCommits(ctx, r.owner(), r.name(), base, head, opts)
	if compareErr != nil {
		return nil, fmt.Errorf("compare commits: %w", classifyRefusal(compareErr, integrations.ErrRevisionsUnavailable))
	}
	result := &integrations.RevisionComparison{
		Status:     integrations.RevisionComparisonStatus(comparison.GetStatus()),
		CommitShas: make([]string, 0, len(comparison.Commits)),
	}
	for _, commit := range comparison.Commits {
		result.CommitShas = append(result.CommitShas, strings.ToLower(commit.GetSHA()))
	}
	result.Truncated = comparison.GetTotalCommits() > len(result.CommitShas) || len(result.CommitShas) > integrations.MaxComparedCommits
	if len(result.CommitShas) > integrations.MaxComparedCommits {
		result.CommitShas = result.CommitShas[:integrations.MaxComparedCommits]
	}
	return result, nil
}

// changedFileStatus is the status of a file GitHub lists with the status, or other for a status without its own
// (copied, changed, unchanged).
func changedFileStatus(status string) schematypes.ChangedFileStatus {
	switch changed := schematypes.ChangedFileStatus(status); changed {
	case schematypes.ChangedFileAdded, schematypes.ChangedFileModified, schematypes.ChangedFileRemoved, schematypes.ChangedFileRenamed:
		return changed
	}
	return schematypes.ChangedFileOther
}
