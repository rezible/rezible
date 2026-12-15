package github

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/go-github/v88/github"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
)

var (
	testReceivedAt        = time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	checkoutLinkingValues = projections.LinkingAttributes{"repository.full_name": "acme/checkout"}
)

type EventProcessorSuite struct {
	test.Suite
}

func TestEventProcessorSuite(t *testing.T) {
	suite.Run(t, &EventProcessorSuite{Suite: test.NewSuite()})
}

func (s *EventProcessorSuite) processTestEvent(source string, payload any) []byte {
	s.T().Helper()
	normalized := s.processTestEvents(source, payload)
	s.Require().Len(normalized, 1)
	return normalized[0].Attributes
}

func (s *EventProcessorSuite) processTestEvents(source string, payload any) ent.NormalizedEvents {
	s.T().Helper()
	encoded, encodeErr := json.Marshal(payload)
	s.Require().NoError(encodeErr)

	event := rez.ProviderEvent{
		Provider:            ProviderName,
		ProviderNamespace:   "installation-1",
		ProviderEventSource: source,
		ProviderEventRef:    "delivery-1",
		Attributes:          encoded,
		ReceivedAt:          testReceivedAt,
	}
	normalized, processErr := EventProcessor{}.ProcessProviderEvent(s.T().Context(), event)
	s.Require().NoError(processErr)
	return normalized
}

// checkoutPullRequestState is pull request 7 of Acme/Checkout, whose default branch is main, as fetched.
func checkoutPullRequestState(merged bool) pullRequestStatePayload {
	pullRequest := &github.PullRequest{
		Number:       github.Ptr(7),
		State:        github.Ptr("open"),
		Title:        github.Ptr("Raise checkout timeout"),
		HTMLURL:      github.Ptr("https://github.com/Acme/Checkout/pull/7"),
		Merged:       github.Ptr(merged),
		Base:         &github.PullRequestBranch{Ref: github.Ptr("main"), SHA: github.Ptr("BASE1")},
		Head:         &github.PullRequestBranch{Ref: github.Ptr("timeout"), SHA: github.Ptr("HEAD1")},
		User:         &github.User{Login: github.Ptr("octocat")},
		ChangedFiles: github.Ptr(1),
	}
	if merged {
		pullRequest.State = github.Ptr("closed")
		pullRequest.MergedAt = &github.Timestamp{Time: testReceivedAt.Add(-time.Minute)}
		pullRequest.MergeCommitSHA = github.Ptr("4F1C0D9E8B7A6F5E4D3C2B1A09F8E7D6C5B4A392")
	}
	return pullRequestStatePayload{
		Repository: &github.Repository{
			ID:            github.Ptr(int64(42)),
			FullName:      github.Ptr("Acme/Checkout"),
			DefaultBranch: github.Ptr("main"),
		},
		PullRequest: pullRequest,
		FetchedAt:   testReceivedAt,
		Files: []pullRequestFile{
			{Filename: "api/timeout.go", Status: "modified", Additions: 3, Deletions: 1},
		},
	}
}

func (s *EventProcessorSuite) TestPushObservesRepositoryByFullName() {
	push := github.PushEvent{
		Ref:   github.Ptr("refs/heads/main"),
		After: github.Ptr("abc123"),
		Repo: &github.PushEventRepository{
			ID:       github.Ptr(int64(42)),
			FullName: github.Ptr("Acme/Checkout"),
		},
	}

	encoded := s.processTestEvent(sourcePushEvent, push)

	var attrs projections.CodeChangeEventAttributes
	s.Require().NoError(json.Unmarshal(encoded, &attrs))
	s.Require().Equal("Acme/Checkout", attrs.Repository.DisplayName)
	s.Require().Equal(checkoutLinkingValues, attrs.Repository.LinkingAttributes)
}

func (s *EventProcessorSuite) TestPullRequestStateObservesRepositoryByFullName() {
	encoded := s.processTestEvent(sourcePullRequestState, checkoutPullRequestState(true))

	var attrs projections.CodeChangeEventAttributes
	s.Require().NoError(json.Unmarshal(encoded, &attrs))
	s.Require().Equal(checkoutLinkingValues, attrs.Repository.LinkingAttributes)
}

func (s *EventProcessorSuite) TestPullRequestStateRecordsProposal() {
	decode := func(payload pullRequestStatePayload) (*ent.NormalizedEvent, *projections.CodeChangeProposal) {
		normalized := s.processTestEvents(sourcePullRequestState, payload)
		s.Require().Len(normalized, 1)
		var attrs projections.CodeChangeEventAttributes
		s.Require().NoError(json.Unmarshal(normalized[0].Attributes, &attrs))
		s.Require().NotNil(attrs.Proposal)
		return normalized[0], attrs.Proposal
	}

	s.Run("a merged pull request records its merge", func() {
		event, proposal := decode(checkoutPullRequestState(true))

		s.Equal("change:42:pr:7", event.ProviderResourceRef)
		s.Equal(testReceivedAt, event.OccurredAt, "the state is as of its fetch")
		mergedAt := testReceivedAt.Add(-time.Minute)
		expected := &projections.CodeChangeProposal{
			Kind:              projections.ProposalKindPullRequest,
			State:             projections.ProposalStateMerged,
			Number:            7,
			Title:             "Raise checkout timeout",
			Author:            "octocat",
			BaseRef:           "main",
			BaseSha:           "base1",
			HeadRef:           "timeout",
			HeadSha:           "head1",
			IntoDefaultBranch: true,
			MergeCommitSha:    "4f1c0d9e8b7a6f5e4d3c2b1a09f8e7d6c5b4a392",
			MergedAt:          &mergedAt,
			URL:               "https://github.com/Acme/Checkout/pull/7",
			ChangedFiles: schematypes.ChangedFilesSummary{
				Files:      []schematypes.ChangedFile{{Path: "api/timeout.go", Status: schematypes.ChangedFileModified, Additions: 3, Deletions: 1}},
				TotalFiles: 1,
			},
		}
		s.Equal(expected, proposal)
	})

	s.Run("an open draft into another branch", func() {
		payload := checkoutPullRequestState(false)
		payload.PullRequest.Draft = github.Ptr(true)
		payload.PullRequest.Base.Ref = github.Ptr("release-1")

		_, proposal := decode(payload)

		s.Equal(projections.ProposalStateOpen, proposal.State)
		s.True(proposal.IsDraft)
		s.False(proposal.IntoDefaultBranch)
		s.Empty(proposal.MergeCommitSha)
		s.Nil(proposal.MergedAt)
	})

	s.Run("closed without merging", func() {
		payload := checkoutPullRequestState(false)
		payload.PullRequest.State = github.Ptr("closed")

		_, proposal := decode(payload)

		s.Equal(projections.ProposalStateClosed, proposal.State)
	})

	s.Run("more changed files than listed is truncated", func() {
		payload := checkoutPullRequestState(false)
		payload.PullRequest.ChangedFiles = github.Ptr(400)

		_, proposal := decode(payload)

		s.Equal(400, proposal.ChangedFiles.TotalFiles)
		s.True(proposal.ChangedFiles.Truncated)
	})
}

func (s *EventProcessorSuite) TestRepositorySyncObservesRepositoryByFullName() {
	repository := githubRepositoryObservedPayload{
		ID:       42,
		FullName: "Acme/Checkout",
	}

	encoded := s.processTestEvent(sourceRepositories, repository)

	var attrs projections.CodeForgeEventAttributes
	s.Require().NoError(json.Unmarshal(encoded, &attrs))
	s.Require().Equal("Acme/Checkout", attrs.DisplayName)
	s.Require().Equal(checkoutLinkingValues, attrs.LinkingAttributes)
}
