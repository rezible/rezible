package genkit

import (
	"context"

	rez "github.com/rezible/rezible"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/samber/do/v2"
)

func Package(ctx context.Context) func(do.Injector) {
	return do.Package(
		do.Lazy(func(i do.Injector) (*AiRuntime, error) {
			svc := NewAiRuntime(do.MustInvoke[rez.Config](i))
			return svc, svc.Init(ctx)
		}),

		do.Lazy(func(i do.Injector) (*WorkflowBuilder, error) {
			return NewWorkflowBuilder(
				do.MustInvoke[*AiRuntime](i),
				do.MustInvoke[rez.AiWorkflowRunner](i),
			), nil
		}),

		do.Lazy(func(i do.Injector) (*Workflow[rezai.ClassifyAgentThreadResponseInput, rezai.ClassifyAgentThreadResponseOutput], error) {
			builder := do.MustInvoke[*WorkflowBuilder](i)
			return builder.DefinePromptWorkflow(rezai.ClassifyAgentThreadResponseDefinition)
		}),
		do.Bind[*Workflow[rezai.ClassifyAgentThreadResponseInput, rezai.ClassifyAgentThreadResponseOutput], rezai.AiClassifyAgentThreadResponseWorkflow](),

		do.Lazy(func(i do.Injector) (*Workflow[rezai.SituationJudgeInput, rezai.SituationJudgeOutput], error) {
			builder := do.MustInvoke[*WorkflowBuilder](i)
			return builder.DefinePromptWorkflow(rezai.JudgeSituationCandidateDefinition)
		}),
		do.Bind[*Workflow[rezai.SituationJudgeInput, rezai.SituationJudgeOutput], rezai.JudgeSituationCandidateWorkflow](),

		do.Lazy(func(i do.Injector) (*AgentCatalogue, error) {
			air := do.MustInvoke[*AiRuntime](i)
			investigationAgent := NewInvestigationAgent(
				do.MustInvoke[rez.Clock](i),
				do.MustInvoke[rez.InvestigationService](i),
				do.MustInvoke[rez.InvestigationOutputService](i),
				do.MustInvoke[rez.KnowledgeGraphQueryService](i),
				do.MustInvoke[rez.SituationService](i),
				do.MustInvoke[rez.ChangePointService](i),
				do.MustInvoke[rez.WatchService](i),
				do.MustInvoke[rez.ChangeProposalService](i),
				do.MustInvoke[rez.IntegrationService](i),
				do.MustInvoke[rez.ProviderReadService](i),
				do.MustInvoke[rez.KnowledgeProposalService](i),
				do.MustInvoke[rez.AiAgentSessionService](i),
				do.MustInvoke[rez.OperationalLearningService](i),
			)
			return NewAgentCatalogue(
				air,
				NewChatAgent(),
				investigationAgent,
				NewLearningExtractorAgent(do.MustInvoke[rez.LearningExtractionService](i)),
			)
		}),
		do.Bind[*AgentCatalogue, rez.AiAgentCatalogue](),
	)
}
