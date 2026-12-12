package eventprojection

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	incsev "github.com/rezible/rezible/ent/incidentseverity"
	"github.com/rezible/rezible/ent/incidenttype"
	"github.com/rezible/rezible/pkg/projections"
)

func (s *ProjectionService) handleIncidentEvent(ctx context.Context, e *projections.IncidentEvent) ([]rez.ProjectedEntityRef, error) {
	event := e.Event
	attrs := e.Attributes

	openedAt := attrs.OpenedAt
	if openedAt.IsZero() {
		openedAt = event.OccurredAt
	}

	incidentRef := rez.ProviderResourceRef{
		Provider:          event.Provider,
		ProviderNamespace: event.ProviderNamespace,
		ResourceRef:       event.ProviderResourceRef,
	}

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) ([]rez.ProjectedEntityRef, error) {
		var projected []rez.ProjectedEntityRef
		queryExisting := tx.Incident.Query().
			Where(
				incident.Provider(incidentRef.Provider),
				incident.ProviderNamespace(incidentRef.ProviderNamespace),
				incident.ProviderResourceRef(incidentRef.ResourceRef),
			)
		existing, existingErr := queryExisting.Only(ent.IncludeArchived(ctx))
		if existingErr != nil {
			if !ent.IsNotFound(existingErr) {
				return nil, fmt.Errorf("query existing incident: %w", existingErr)
			}
		}
		if existing != nil && existing.ArchiveTime != nil {
			return projected, nil
		}

		severityID, severityErr := s.saveProjectedIncidentSeverity(ctx, attrs)
		if severityErr != nil {
			return nil, fmt.Errorf("upsert incident severity: %w", severityErr)
		}

		typeID, typeErr := s.saveProjectedIncidentType(ctx, attrs)
		if typeErr != nil {
			return nil, fmt.Errorf("upsert incident type: %w", typeErr)
		}

		if existing != nil &&
			existing.Title == attrs.Title &&
			existing.Summary == attrs.Summary &&
			existing.SeverityID != nil && *existing.SeverityID == severityID &&
			existing.TypeID != nil && *existing.TypeID == typeID &&
			existing.OpenedAt.Equal(openedAt) {
			return projected, nil
		}

		observeParams := rez.RecordObservedIncidentParams{
			ProviderResourceRef: incidentRef,
			Title:               attrs.Title,
			Summary:             attrs.Summary,
			SeverityID:          severityID,
			TypeID:              typeID,
			OpenedAt:            openedAt,
		}
		incidentID, observeErr := s.incidents.RecordObservedIncident(ctx, observeParams)
		if observeErr != nil {
			return nil, fmt.Errorf("observe incident: %w", observeErr)
		}
		projected = append(projected, rez.ProjectedEntityRef{
			Kind: projections.KindIncident,
			Id:   incidentID,
		})

		return projected, nil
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
