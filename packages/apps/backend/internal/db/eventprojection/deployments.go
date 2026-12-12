package eventprojection

import (
	"context"
	"fmt"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/projections"
)

func (s *ProjectionService) handleDeploymentEvent(ctx context.Context, e *projections.DeploymentEvent) ([]rez.ProjectedEntityRef, error) {
	if e.Attributes.EnvironmentScope.Resolved == nil {
		// Unresolved reports record nothing.
		return nil, nil
	}
	params := rez.RecordDeploymentParams{
		Event:          e.Event,
		IngestEvidence: s.ingestDeploymentEvidence,
	}
	if recordErr := s.changePoints.RecordDeployment(ctx, params); recordErr != nil {
		return nil, fmt.Errorf("record deployment: %w", recordErr)
	}
	return nil, nil
}

// ingestDeploymentEvidence ingests a recorded phase's involvement evidence.
func (s *ProjectionService) ingestDeploymentEvidence(ctx context.Context, event *ent.NormalizedEvent) error {
	phase, decodeErr := projections.DecodeDeploymentEvent(event)
	if decodeErr != nil {
		return fmt.Errorf("decode deployment phase: %w", decodeErr)
	}
	evidence := s.deploymentEvidence(phase)
	if len(evidence) == 0 {
		return nil
	}
	if ingestErr := s.knowledge.IngestEvidence(ctx, event, evidence...); ingestErr != nil {
		return fmt.Errorf("deployment involvement: %w", ingestErr)
	}
	return nil
}

// deploymentEvidence is the phase's involvement evidence: the deployed service and the repository, each when it
// names one.
func (s *ProjectionService) deploymentEvidence(e *projections.DeploymentEvent) []rez.KnowledgeEvidenceRef {
	var evidence []rez.KnowledgeEvidenceRef
	if service := e.Attributes.Service; service != nil {
		serviceRef := service.KnowledgeEntityRef()
		evidence = append(evidence, rez.KnowledgeEvidenceRef{
			Kind:         projectionEvidenceKind(e.Event),
			Assertion:    projections.AssertionDeploymentService,
			EffectiveAt:  e.Event.OccurredAt,
			Authority:    schematypes.KnowledgeAuthorityObserved,
			SubjectState: schematypes.KnowledgeGraphSubjectState{DisplayName: service.DisplayName},
			Subject:      rez.KnowledgeSubjectRef{Entity: &serviceRef},
		})
	}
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
	return evidence
}
