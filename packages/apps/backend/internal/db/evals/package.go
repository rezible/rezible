package evals

import (
	rez "github.com/rezible/rezible"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/samber/do/v2"
)

// Package provides the evaluation integration, and the targets and services the evals commands run. It is part
// of every run: the integration and its event processor are always registered, but only agentEvaluationProfile
// makes the integration available.
var Package = do.Package(
	do.Lazy(func(i do.Injector) (*Integration, error) {
		return NewIntegration(do.MustInvoke[rez.Clock](i), false), nil
	}),

	do.Lazy(func(i do.Injector) ([]WorkflowTarget, error) {
		workflows := Workflows{
			JudgeSituationCandidate: do.MustInvoke[rezai.JudgeSituationCandidateWorkflow](i),
		}
		return workflows.Targets()
	}),

	do.Lazy(func(i do.Injector) (*AgentEvalService, error) {
		return NewAgentEvalService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.AuthSessionService](i),
			do.MustInvoke[rez.IntegrationService](i),
			do.MustInvoke[rez.EnvironmentService](i),
			do.MustInvoke[rez.EnvironmentResolver](i),
			do.MustInvoke[rez.ProviderEventIngester](i),
			do.MustInvoke[rez.EventProjectionService](i),
			do.MustInvoke[rez.SituationObservationService](i),
			do.MustInvoke[rez.SituationService](i),
			do.MustInvoke[rez.InvestigationService](i),
			do.MustInvoke[rez.OperationalLearningService](i),
			do.MustInvoke[rez.LearningExtractionService](i),
		), nil
	}),
)
