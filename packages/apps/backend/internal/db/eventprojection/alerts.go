package eventprojection

import (
	"context"
	"fmt"
	"github.com/rezible/rezible/pkg/knowledgegraph"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/projections"
)

const (
	knowledgeAssertionAlertDefinitionObserved = "alert_definition_observed"
	knowledgeAssertionAlertEntityObserved     = "alert_related_entity_observed"
	knowledgeAssertionAlertObservesEntity     = "alert_observes_entity"
)

func (s *ProjectionService) handleAlertInstanceEvent(ctx context.Context, e *projections.AlertInstanceEvent) ([]rez.ProjectedEntityRef, error) {
	event := e.Event
	attrs := e.Attributes

	alertResourceRef := rez.ProviderResourceRef{
		Provider:          event.Provider,
		ProviderNamespace: event.ProviderNamespace,
		ResourceRef:       event.ProviderResourceRef,
	}
	instance := rez.AlertInstanceValues{
		InstanceID: attrs.InstanceID,
		Labels:     attrs.Labels,
		Summary:    attrs.Summary,
		Severity:   schematypes.SignalSeverity(attrs.Severity),
		Firing:     attrs.State == projections.AlertStateFiring,
		StartedAt:  attrs.StartedAt,
		EndedAt:    attrs.EndedAt,
	}
	// A notification outside a watched environment writes no graph or definition records: a firing one is
	// dropped, and a resolution only settles a window already open in its pinned environment and segment.
	resolved := attrs.EnvironmentScope.Resolved
	if resolved == nil || resolved.WatchMode != environment.WatchModeWatched {
		if instance.Firing {
			return nil, nil
		}
		settleParams := rez.SettleAlertWindowParams{
			Event:         event,
			DefinitionRef: alertResourceRef,
			Instance:      instance,
		}
		if settleErr := s.alerts.SettleAlertWindow(ctx, settleParams); settleErr != nil {
			return nil, fmt.Errorf("settle alert window: %w", settleErr)
		}
		return nil, nil
	}
	instance.EnvironmentID = resolved.EnvironmentID
	instance.EnvironmentSegmentID = resolved.EnvironmentSegmentID

	alertEntityRef := rez.KnowledgeEntityRef{
		Category:            kne.CategorySignal,
		Kind:                knowledgegraph.EntityKindAlert,
		ProviderResourceRef: alertResourceRef,
	}
	alertProperties := map[string]any{
		"definition": attrs.Definition,
	}
	if attrs.RunbookURL != "" {
		alertProperties["runbook_url"] = attrs.RunbookURL
	}
	alertEntityEvidence := rez.KnowledgeEvidenceRef{
		Kind:        projectionEvidenceKind(event),
		Assertion:   knowledgeAssertionAlertDefinitionObserved,
		StateMode:   ke.StateModeReplace,
		EffectiveAt: event.OccurredAt,
		Authority:   schematypes.KnowledgeAuthorityDeclared,
		SubjectState: schematypes.KnowledgeGraphSubjectState{
			DisplayName: attrs.Title,
			Description: attrs.Description,
			Properties:  alertProperties,
		},
		Subject: rez.KnowledgeSubjectRef{Entity: &alertEntityRef},
	}

	evidenceKind := projectionEvidenceKind(event)
	supportingEvidence := make([]rez.KnowledgeEvidenceRef, 0, len(attrs.ObservedEntities)*2)
	for _, observed := range projections.SortEntityObservations(attrs.ObservedEntities) {
		observedEntityRef := observed.KnowledgeEntityRef()
		entityEvidence := rez.KnowledgeEvidenceRef{
			Kind:        evidenceKind,
			Assertion:   knowledgeAssertionAlertEntityObserved,
			EffectiveAt: event.OccurredAt,
			Authority:   schematypes.KnowledgeAuthorityObserved,
			SubjectState: schematypes.KnowledgeGraphSubjectState{
				DisplayName: observed.DisplayName,
				Description: observed.Description,
				Properties:  observed.Properties,
			},
			Subject: rez.KnowledgeSubjectRef{Entity: &observedEntityRef},
		}
		relationshipRef := rez.KnowledgeRelationshipRef{
			Predicate:           knr.PredicateObserves,
			ProviderResourceRef: projections.DerivedRelationshipRef(knr.PredicateObserves, alertResourceRef, observed.Ref),
			Source:              alertEntityRef,
			Target:              observedEntityRef,
		}
		relationshipEvidence := rez.KnowledgeEvidenceRef{
			Kind:        evidenceKind,
			Assertion:   knowledgeAssertionAlertObservesEntity,
			EffectiveAt: event.OccurredAt,
			Authority:   schematypes.KnowledgeAuthorityDeclared,
			Subject:     rez.KnowledgeSubjectRef{Relationship: &relationshipRef},
			SubjectState: schematypes.KnowledgeGraphSubjectState{
				DisplayName: "Observes " + observed.DisplayName,
			},
		}
		supportingEvidence = append(supportingEvidence, entityEvidence, relationshipEvidence)
	}

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, _ *ent.Client) ([]rez.ProjectedEntityRef, error) {
		subj, ingestErr := s.ingestSubjectEvidence(ctx, event, alertEntityEvidence, supportingEvidence...)
		if ingestErr != nil {
			return nil, fmt.Errorf("alert knowledge evidence: %w", ingestErr)
		} else if subj.EntityID == nil {
			return nil, fmt.Errorf("nil subject entity")
		}

		recordParams := rez.RecordAlertInstanceParams{
			Event: event,
			Definition: rez.AlertDefinitionValues{
				KnowledgeEntityID:        *subj.EntityID,
				Title:                    attrs.Title,
				Description:              attrs.Description,
				Definition:               attrs.Definition,
				Expression:               attrs.Expression,
				ExpressionOrigin:         attrs.ExpressionOrigin,
				ResolutionTimeoutSeconds: attrs.ResolutionTimeoutSeconds,
				IdentityGroupLabels:      attrs.IdentityGroupLabels,
			},
			Instance: instance,
		}
		definition, recordErr := s.alerts.RecordAlertInstance(ctx, recordParams)
		if recordErr != nil {
			return nil, fmt.Errorf("record alert instance: %w", recordErr)
		}

		projected := []rez.ProjectedEntityRef{{
			Kind: knowledgegraph.EntityKindAlert,
			Id:   definition.ID,
		}}
		return projected, nil
	})
}
