package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/google/go-github/v88/github"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/projections"
)

const zeroSHA = "0000000000000000000000000000000000000000"

// EventProcessor normalizes GitHub provider events. It has no dependencies.
type EventProcessor struct{}

func (p EventProcessor) ProcessProviderEvent(ctx context.Context, prov rez.ProviderEvent) (ent.NormalizedEvents, error) {
	return (&eventProcessor{event: &prov}).process()
}

type eventProcessor struct {
	event *rez.ProviderEvent
}

func (p *eventProcessor) process() (ent.NormalizedEvents, error) {
	switch p.event.ProviderEventSource {
	case sourcePushEvent:
		return p.processPushEvent()
	case sourcePullRequestState:
		return p.processPullRequestState()
	case sourceRepositories:
		return p.processRepoObserved()
	default:
		return nil, fmt.Errorf("unknown provider event source: %s", p.event.ProviderEventSource)
	}
}

func (p *eventProcessor) processPushEvent() (ent.NormalizedEvents, error) {
	var event github.PushEvent
	if decodeErr := json.Unmarshal(p.event.Attributes, &event); decodeErr != nil {
		return nil, fmt.Errorf("unmarshal push event: %w", decodeErr)
	}
	if event.GetAfter() == zeroSHA {
		return nil, nil
	}
	repository := event.GetRepo()
	if repository == nil || repository.GetID() == 0 {
		return nil, fmt.Errorf("push event missing repository id")
	}
	occurredAt := p.event.ReceivedAt
	if headCommit := event.GetHeadCommit(); headCommit != nil && !headCommit.GetTimestamp().Time.IsZero() {
		occurredAt = headCommit.GetTimestamp().Time
	}
	// A push is kept as source evidence of the repository; it records no proposal.
	attrs := projections.CodeChangeEventAttributes{
		Repository:  p.repositoryObservation(repository.GetID(), repository.GetFullName(), repository.GetHTMLURL()),
		DisplayName: event.GetRef(),
	}
	encodedAttrs, encodeErr := projections.EncodeAttributes(attrs)
	if encodeErr != nil {
		return nil, fmt.Errorf("encode change event attributes: %w", encodeErr)
	}
	result := &ent.NormalizedEvent{
		Provider:            ProviderName,
		ProviderNamespace:   p.event.ProviderNamespace,
		ProviderResourceRef: fmt.Sprintf("change:%d:%s", repository.GetID(), event.GetAfter()),
		ProviderEventSource: p.event.ProviderEventSource,
		ProviderEventRef:    p.event.ProviderEventRef,
		Kind:                projections.KindCodeChange,
		OccurredAt:          occurredAt,
		ReceivedAt:          p.event.ReceivedAt,
		Attributes:          encodedAttrs,
	}
	return ent.NormalizedEvents{result}, nil
}

func (p *eventProcessor) processRepoObserved() (ent.NormalizedEvents, error) {
	var payload githubRepositoryObservedPayload
	if decodeErr := json.Unmarshal(p.event.Attributes, &payload); decodeErr != nil {
		return nil, fmt.Errorf("unmarshal repository observed event: %w", decodeErr)
	}
	if payload.FullName == "" || payload.ID == 0 {
		return nil, fmt.Errorf("repository observed payload missing repository identity")
	}
	occurredAt := payload.UpdatedAt
	if occurredAt.IsZero() {
		occurredAt = payload.CreatedAt
	}
	if occurredAt.IsZero() {
		occurredAt = p.event.ReceivedAt
	}
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}
	attrs := projections.CodeForgeEventAttributes{
		DisplayName:       payload.FullName,
		URL:               payload.HTMLURL,
		LinkingAttributes: projections.RepositoryLinkingAttributes(payload.FullName),
	}
	encodedAttrs, encodeErr := projections.EncodeAttributes(attrs)
	if encodeErr != nil {
		return nil, fmt.Errorf("encode repository observed attributes: %w", encodeErr)
	}
	receivedAt := p.event.ReceivedAt
	if receivedAt.IsZero() {
		receivedAt = occurredAt
	}
	result := &ent.NormalizedEvent{
		Provider:            ProviderName,
		ProviderNamespace:   p.event.ProviderNamespace,
		ProviderResourceRef: strconv.FormatInt(payload.ID, 10),
		ProviderEventSource: p.event.ProviderEventSource,
		ProviderEventRef:    p.event.ProviderEventRef,
		Kind:                projections.KindCodeForge,
		OccurredAt:          occurredAt,
		ReceivedAt:          receivedAt,
		Attributes:          encodedAttrs,
	}
	return ent.NormalizedEvents{result}, nil
}
