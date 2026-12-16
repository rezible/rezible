package integrations

import (
	"context"
	"errors"

	rez "github.com/rezible/rezible"
)

// ErrRevisionsUnavailable is a comparison the provider refuses for a reason retrying does not change, such as a
// repository the installation can no longer read or a revision the provider does not know.
var ErrRevisionsUnavailable = errors.New("revisions cannot be compared")

// MaxComparedCommits is how many commits a revision comparison lists before it is truncated.
const MaxComparedCommits = 250

type CompareRevisionsParams struct {
	Repository rez.ProviderResourceRef
	Base, Head string
}

// RevisionComparisonStatus is how a comparison's head relates to its base.
type RevisionComparisonStatus string

const (
	// RevisionsAhead is a head that descends from the base.
	RevisionsAhead RevisionComparisonStatus = "ahead"
	// RevisionsBehind is a head the base descends from: the range is reversed.
	RevisionsBehind RevisionComparisonStatus = "behind"
	// RevisionsDiverged is a head and base that each have commits the other lacks.
	RevisionsDiverged  RevisionComparisonStatus = "diverged"
	RevisionsIdentical RevisionComparisonStatus = "identical"
)

type RevisionComparison struct {
	Status RevisionComparisonStatus
	// CommitShas are the lower-case commits reachable from the head and not from the base.
	CommitShas []string
	// Truncated is set when the range holds more commits than CommitShas lists.
	Truncated bool
}

// RepositoryReader compares a repository's revisions an installation reports, on demand and within fixed limits.
// Results are returned to the caller and are never ingested as provider events.
type RepositoryReader interface {
	// CheckRepositoriesAvailable returns why the installation cannot read repositories, or nil, without calling
	// the provider or exchanging credentials.
	CheckRepositoriesAvailable() error
	// ReadsRepository reports whether the installation can read the repository with the alias, without calling
	// the provider.
	ReadsRepository(repository rez.ProviderResourceRef) bool
	// CompareRevisions lists the commits reachable from Head and not from Base, oldest first, up to
	// MaxComparedCommits. It returns ErrRevisionsUnavailable when the provider cannot compare them.
	CompareRevisions(ctx context.Context, params CompareRevisionsParams) (*RevisionComparison, error)
}
