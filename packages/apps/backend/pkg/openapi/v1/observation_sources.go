package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/pkg/openapi"
)

type ObservationSourcesHandler interface {
	SetObservationSourceAttention(context.Context, *SetObservationSourceAttentionRequest) (*SetObservationSourceAttentionResponse, error)
}

func (o operations) RegisterObservationSources(api huma.API) {
	huma.Register(api, SetObservationSourceAttention, o.SetObservationSourceAttention)
}

type (
	ObservationSource struct {
		Id         uuid.UUID                   `json:"id"`
		Attributes ObservationSourceAttributes `json:"attributes"`
	}

	ObservationSourceAttributes struct {
		Kind      string                     `json:"kind" enum:"alert_definition"`
		Attention ObservationSourceAttention `json:"attention"`
	}

	ObservationSourceAttention struct {
		Level string     `json:"level" enum:"default,watch_only,join_only"`
		SetAt *time.Time `json:"setAt,omitempty" doc:"When the level last changed; absent until it first changes"`
	}
)

func ObservationSourceFromEnt(source *ent.ObservationSource) ObservationSource {
	return ObservationSource{
		Id: source.ID,
		Attributes: ObservationSourceAttributes{
			Kind:      string(source.Kind()),
			Attention: ObservationSourceAttentionFromEnt(source),
		},
	}
}

func ObservationSourceAttentionFromEnt(source *ent.ObservationSource) ObservationSourceAttention {
	return ObservationSourceAttention{Level: source.AttentionLevel.String(), SetAt: source.AttentionSetAt}
}

var observationSourcesTags = []string{"Observation Sources"}

var SetObservationSourceAttention = openapi.Operation{
	OperationID: "set-observation-source-attention",
	Method:      http.MethodPut,
	Path:        "/observation_sources/{id}/attention",
	Summary:     "Set Observation Source Attention",
	Tags:        observationSourcesTags,
	Errors:      ErrorCodes(),
}

type SetObservationSourceAttentionAttributes struct {
	Level observationsource.AttentionLevel `json:"level" enum:"default,watch_only,join_only"`
}
type SetObservationSourceAttentionRequest IdRequestWithBody[SetObservationSourceAttentionAttributes]
type SetObservationSourceAttentionResponse ItemResponse[ObservationSource]
