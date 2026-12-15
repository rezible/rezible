package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
)

type EventsHandler interface {
	ListEvents(context.Context, *ListEventsRequest) (*ListEventsResponse, error)
	GetEvent(context.Context, *GetEventRequest) (*GetEventResponse, error)
}

func (o operations) RegisterEvents(api huma.API) {
	huma.Register(api, ListEvents, o.ListEvents)
	huma.Register(api, GetEvent, o.GetEvent)
}

type (
	Event struct {
		Id         uuid.UUID       `json:"id"`
		Attributes EventAttributes `json:"attributes"`
	}

	EventAttributes struct {
		Kind                string              `json:"kind"`
		OccurredAt          time.Time           `json:"occurredAt"`
		ReceivedAt          time.Time           `json:"receivedAt"`
		ResourceRef         ProviderResourceRef `json:"resourceRef"`
		ProviderEventSource string              `json:"providerEventSource"`
		ProviderEventRef    string              `json:"providerEventRef"`
		IntegrationId       *uuid.UUID          `json:"integrationId,omitempty"`
		Attributes          []byte              `json:"attributes"`
		Projection          *EventProjection    `json:"projection,omitempty"`
		Failure             *EventFailure       `json:"failure,omitempty" doc:"Present when work on the event failed and will not be retried"`
	}

	EventFailure struct {
		FailedAt time.Time `json:"failedAt"`
		Reason   string    `json:"reason"`
	}

	EventProjection struct {
		Id         uuid.UUID                 `json:"id"`
		Attributes EventProjectionAttributes `json:"attributes"`
	}

	EventProjectionAttributes struct {
		CompletedAt time.Time                   `json:"completedAt"`
		Entities    []EventProjectionEntity     `json:"entities"`
		SkippedRefs []EventProjectionSkippedRef `json:"skippedRefs"`
	}

	EventProjectionSkippedRef struct {
		Reason      string `json:"reason"`
		ResourceRef string `json:"resourceRef"`
		Error       string `json:"error"`
	}

	EventProjectionEntity struct {
		EntityId   uuid.UUID `json:"entityId"`
		EntityKind string    `json:"entityKind"`
	}
)

func EventFromEnt(e *ent.NormalizedEvent) Event {
	attr := EventAttributes{
		Kind:       e.Kind,
		OccurredAt: e.OccurredAt,
		ReceivedAt: e.ReceivedAt,
		ResourceRef: ProviderResourceRefFromRez(rez.ProviderResourceRef{
			Provider:          e.Provider,
			ProviderNamespace: e.ProviderNamespace,
			ResourceRef:       e.ProviderResourceRef,
		}),
		ProviderEventSource: e.ProviderEventSource,
		ProviderEventRef:    e.ProviderEventRef,
		IntegrationId:       e.IntegrationID,
		Attributes:          e.Attributes,
	}
	if e.Edges.Projection != nil {
		projection := EventProjectionFromEnt(e.Edges.Projection)
		attr.Projection = &projection
	}
	if e.FailedAt != nil && e.FailureReason != nil {
		attr.Failure = &EventFailure{FailedAt: *e.FailedAt, Reason: *e.FailureReason}
	}

	return Event{Id: e.ID, Attributes: attr}
}

func EventProjectionFromEnt(p *ent.NormalizedEventProjection) EventProjection {
	attr := EventProjectionAttributes{
		CompletedAt: p.CompletedAt,
		SkippedRefs: make([]EventProjectionSkippedRef, len(p.SkippedRefs)),
		Entities:    make([]EventProjectionEntity, len(p.Edges.ProjectionEntities)),
	}

	for i, skipped := range p.SkippedRefs {
		attr.SkippedRefs[i] = EventProjectionSkippedRef{Reason: string(skipped.Reason), ResourceRef: skipped.ResourceRef, Error: skipped.Error}
	}

	for i, e := range p.Edges.ProjectionEntities {
		attr.Entities[i] = EventProjectionEntityFromEnt(e)
	}

	return EventProjection{Id: p.ID, Attributes: attr}
}

func EventProjectionEntityFromEnt(e *ent.NormalizedEventProjectionEntity) EventProjectionEntity {
	return EventProjectionEntity{
		EntityId:   e.DomainEntityID,
		EntityKind: e.DomainEntityKind,
	}
}

var EventsTags = []string{"Events"}

// ops

var ListEvents = huma.Operation{
	OperationID: "list-events",
	Method:      http.MethodGet,
	Path:        "/events",
	Summary:     "List Events",
	Tags:        EventsTags,
	Errors:      ErrorCodes(),
}

type ListEventsRequest struct {
	PaginationRequest
	Kind           []string  `query:"kind" required:"false" doc:"Lists only events of any of these kinds; absent lists every kind"`
	SituationId    uuid.UUID `query:"situationId,omitempty"`
	AnalysisId     uuid.UUID `query:"analysisId,omitempty"`
	AlertId        uuid.UUID `query:"alertId,omitempty" doc:"Only notifications of this alert"`
	From           time.Time `query:"from"`
	To             time.Time `query:"to"`
	WithProjection bool      `query:"withProjection"`
}
type ListEventsResponse PaginatedResponse[Event]

var GetEvent = huma.Operation{
	OperationID: "get-event",
	Method:      http.MethodGet,
	Path:        "/events/{id}",
	Summary:     "Get Event",
	Tags:        EventsTags,
	Errors:      ErrorCodes(),
}

type GetEventRequest struct {
	IdRequest
	WithProjection bool `query:"withProjection"`
}
type GetEventResponse ItemResponse[Event]
