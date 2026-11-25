package eventprojection

import (
	"context"
	"fmt"

	rez "github.com/rezible/rezible"
	cp "github.com/rezible/rezible/ent/changepoint"
	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/projections"
)

func (s *ProjectionService) handleDeploymentEvent(ctx context.Context, e *projections.DeploymentEvent) ([]rez.ProjectedEntityRef, error) {
	resolved := e.Attributes.EnvironmentScope.Resolved
	if resolved == nil {
		// Unresolved reports record nothing.
		return nil, nil
	}
	recordParams := rez.RecordChangePointParams{
		Event:                e.Event,
		OccurredAt:           e.Event.OccurredAt,
		EnvironmentID:        &resolved.EnvironmentID,
		EnvironmentSegmentID: resolved.EnvironmentSegmentID,
	}
	if resolved.WatchMode == environment.WatchModePassive {
		// A report in a passive environment only updates a deployment already recorded, in its pinned
		// environment and segment, and otherwise records nothing.
		queryPoint := s.db.Client(ctx).ChangePoint.Query().
			Where(
				cp.Kind(e.Event.Kind),
				cp.Provider(e.Event.Provider),
				cp.ProviderNamespace(e.Event.ProviderNamespace),
				cp.ProviderResourceRef(e.Event.ProviderResourceRef),
			)
		recorded, existsErr := queryPoint.Exist(ctx)
		if existsErr != nil {
			return nil, fmt.Errorf("query deployment: %w", existsErr)
		}
		if !recorded {
			return nil, nil
		}
		recordParams.UpdateOnly = true
	}

	serviceRef := e.Attributes.Service.KnowledgeEntityRef()
	evidence := []rez.KnowledgeEvidenceRef{{
		Kind:         projectionEvidenceKind(e.Event),
		Assertion:    projections.AssertionDeploymentService,
		EffectiveAt:  e.Event.OccurredAt,
		Authority:    schematypes.KnowledgeAuthorityObserved,
		SubjectState: schematypes.KnowledgeGraphSubjectState{DisplayName: e.Attributes.Service.DisplayName},
		Subject:      rez.KnowledgeSubjectRef{Entity: &serviceRef},
	}}
	if repository := e.Attributes.Repository; repository != nil {
		repositoryRef := repository.KnowledgeEntityRef()
		evidence = append(evidence, rez.KnowledgeEvidenceRef{
			Kind:         projectionEvidenceKind(e.Event),
			Assertion:    projections.AssertionDeploymentRepository,
			EffectiveAt:  e.Event.OccurredAt,
			Authority:    schematypes.KnowledgeAuthorityObserved,
			SubjectState: schematypes.KnowledgeGraphSubjectState{DisplayName: repository.DisplayName},
			Subject:      rez.KnowledgeSubjectRef{Entity: &repositoryRef},
		})
	}
	if ingestErr := s.knowledge.IngestEvidence(ctx, e.Event, evidence...); ingestErr != nil {
		return nil, fmt.Errorf("deployment involvement: %w", ingestErr)
	}
	if recordErr := s.changePoints.RecordChangePoint(ctx, recordParams); recordErr != nil {
		return nil, fmt.Errorf("record deployment: %w", recordErr)
	}
	return nil, nil
}
