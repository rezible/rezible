package eventprojection

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	incsev "github.com/rezible/rezible/ent/incidentseverity"
	"github.com/rezible/rezible/ent/incidenttype"
	"github.com/rezible/rezible/pkg/projections"
)

// handleIncidentEvent records the incident observation. Observations apply in the provider's order: its update
// time, or else its event time. One that would not change the incident is skipped before it upserts its
// severity and type.
func (s *ProjectionService) handleIncidentEvent(ctx context.Context, e *projections.IncidentEvent) ([]rez.ProjectedEntityRef, error) {
	event := e.Event
	attrs := e.Attributes

	openedAt := attrs.OpenedAt
	if openedAt.IsZero() {
		openedAt = event.OccurredAt
	}
	observedAt := event.OccurredAt
	if attrs.SourceUpdatedAt != nil && !attrs.SourceUpdatedAt.IsZero() {
		observedAt = *attrs.SourceUpdatedAt
	}
	observeParams := rez.RecordObservedIncidentParams{
		ProviderResourceRef: rez.ProviderResourceRef{
			Provider:          event.Provider,
			ProviderNamespace: event.ProviderNamespace,
			ResourceRef:       event.ProviderResourceRef,
		},
		Title:      attrs.Title,
		Summary:    attrs.Summary,
		OpenedAt:   openedAt,
		ResolvedAt: attrs.ResolvedAt,
		ObservedAt: observedAt,
	}

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) ([]rez.ProjectedEntityRef, error) {
		// The freshness check serializes the incident's observations until this transaction ends, so the
		// observation is still fresh when it is recorded.
		fresh, freshErr := s.incidents.IsObservationFresh(ctx, observeParams)
		if freshErr != nil {
			return nil, fmt.Errorf("check incident observation: %w", freshErr)
		}
		if !fresh {
			return nil, nil
		}

		severityID, severityErr := s.saveProjectedIncidentSeverity(ctx, attrs)
		if severityErr != nil {
			return nil, fmt.Errorf("upsert incident severity: %w", severityErr)
		}
		typeID, typeErr := s.saveProjectedIncidentType(ctx, attrs)
		if typeErr != nil {
			return nil, fmt.Errorf("upsert incident type: %w", typeErr)
		}

		observeParams.SeverityID = severityID
		observeParams.TypeID = typeID
		incidentID, observeErr := s.incidents.RecordObservedIncident(ctx, observeParams)
		if observeErr != nil {
			return nil, fmt.Errorf("observe incident: %w", observeErr)
		}
		return []rez.ProjectedEntityRef{{Kind: projections.KindIncident, Id: incidentID}}, nil
	})
}

// saveProjectedIncidentSeverity creates the severity of the given name, or returns the existing one with the
// event's rank when it has one. It is an upsert, so concurrent projections of one severity settle on one row.
func (s *ProjectionService) saveProjectedIncidentSeverity(ctx context.Context, attributes projections.IncidentEventAttributes) (uuid.UUID, error) {
	rank := 0
	if attributes.SeverityRank != nil {
		rank = *attributes.SeverityRank
	}
	upsertSeverity := s.db.Client(ctx).IncidentSeverity.Create().
		SetName(attributes.SeverityRef).
		SetRank(rank).
		OnConflictColumns(incsev.FieldTenantID, incsev.FieldName)
	if attributes.SeverityRank != nil {
		upsertSeverity = upsertSeverity.UpdateRank()
	} else {
		upsertSeverity = upsertSeverity.Ignore()
	}
	severityID, upsertErr := upsertSeverity.ID(ctx)
	if upsertErr != nil {
		return uuid.Nil, fmt.Errorf("upsert incident severity: %w", upsertErr)
	}
	return severityID, nil
}

// saveProjectedIncidentType creates the type of the given name, or returns the existing one. It is an upsert, so
// concurrent projections of one type settle on one row.
func (s *ProjectionService) saveProjectedIncidentType(ctx context.Context, attributes projections.IncidentEventAttributes) (uuid.UUID, error) {
	upsertType := s.db.Client(ctx).IncidentType.Create().
		SetName(attributes.TypeRef).
		OnConflictColumns(incidenttype.FieldTenantID, incidenttype.FieldName).
		Ignore()
	typeID, upsertErr := upsertType.ID(ctx)
	if upsertErr != nil {
		return uuid.Nil, fmt.Errorf("upsert incident type: %w", upsertErr)
	}
	return typeID, nil
}
