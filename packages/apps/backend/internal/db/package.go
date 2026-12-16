package db

import (
	rez "github.com/rezible/rezible"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/samber/do/v2"
)

type (
	JobWorkers      []jobs.WorkerDefinition
	MessageHandlers []rez.MessageEventHandler
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (rez.SituationsConfig, error) {
		return do.MustInvoke[rez.Config](i).Situations, nil
	}),

	do.Lazy(func(i do.Injector) ([]rez.SituationObservationSource, error) {
		return []rez.SituationObservationSource{
			NewAlertEpisodeObservationSource(do.MustInvoke[rez.Database](i), do.MustInvoke[rez.Clock](i)),
			NewWatchFindingObservationSource(do.MustInvoke[rez.Database](i)),
			NewHumanReportObservationSource(do.MustInvoke[rez.Database](i)),
		}, nil
	}),

	do.Lazy(func(i do.Injector) (*AiWorkflowRunner, error) {
		return NewAiWorkflowRunner(), nil
	}),
	do.Bind[*AiWorkflowRunner, rez.AiWorkflowRunner](),

	do.Lazy(func(i do.Injector) (*ProviderEventIngester, error) {
		return NewProviderEventIngester(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.ProviderEventProcessorRegistry](i),
			do.MustInvoke[rez.EventProjectionService](i),
			do.MustInvoke[rez.KnowledgeGraphIngestionService](i),
		), nil
	}),
	do.Bind[*ProviderEventIngester, rez.ProviderEventIngester](),

	do.Lazy(func(i do.Injector) (*ProviderEventPipelineService, error) {
		return NewProviderEventPipelineService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.ProviderEventIngester](i),
		)
	}),
	do.Bind[*ProviderEventPipelineService, rez.ProviderEventPipelineService](),

	do.Lazy(func(i do.Injector) (*IntegrationInstallationsService, error) {
		return NewIntegrationInstallationsService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*IntegrationInstallationsService, rez.IntegrationInstallationLookup](),

	do.Lazy(func(i do.Injector) (*IntegrationsService, error) {
		return NewIntegrationsService(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[frontend.Links](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.IntegrationInstallationLookup](i),
			do.MustInvoke[*integrations.Registry](i),
		)
	}),
	do.Bind[*IntegrationsService, rez.IntegrationService](),

	do.Lazy(func(i do.Injector) (*ChangePointService, error) {
		return NewChangePointService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.ChangeProposalService](i),
		)
	}),
	do.Bind[*ChangePointService, rez.ChangePointService](),

	do.Lazy(func(i do.Injector) (*DeploymentAttributionService, error) {
		return NewDeploymentAttributionService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.IntegrationService](i),
			do.MustInvoke[*ChangePointService](i),
		), nil
	}),

	do.Lazy(func(i do.Injector) (*ChangeProposalService, error) {
		return NewChangeProposalService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.JobService](i),
		), nil
	}),
	do.Bind[*ChangeProposalService, rez.ChangeProposalService](),

	do.Lazy(func(i do.Injector) ([]OrganizationSeeder, error) {
		return []OrganizationSeeder{
			NewEnvironmentOrganizationSeeder(do.MustInvoke[rez.Database](i)),
		}, nil
	}),

	do.Lazy(func(i do.Injector) (*OrganizationService, error) {
		return NewOrganizationService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[[]OrganizationSeeder](i),
		)
	}),
	do.Bind[*OrganizationService, rez.OrganizationService](),

	do.Lazy(func(i do.Injector) (*EnvironmentService, error) {
		return NewEnvironmentService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.IntegrationService](i),
		), nil
	}),
	do.Bind[*EnvironmentService, rez.EnvironmentService](),

	do.Lazy(func(i do.Injector) (*AutoWatchDefinitionService, error) {
		return NewAutoWatchDefinitionService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.IntegrationService](i),
		), nil
	}),
	do.Bind[*AutoWatchDefinitionService, rez.AutoWatchDefinitionService](),

	do.Lazy(func(i do.Injector) (*EntityHealthService, error) {
		return NewEntityHealthService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.IntegrationService](i),
		), nil
	}),
	do.Bind[*EntityHealthService, rez.EntityHealthService](),

	do.Lazy(func(i do.Injector) (*WatchService, error) {
		return NewWatchService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.AutoWatchDefinitionService](i),
			do.MustInvoke[rez.IntegrationService](i),
		), nil
	}),
	do.Bind[*WatchService, rez.WatchService](),

	do.Lazy(func(i do.Injector) (*OutcomeVerificationService, error) {
		return NewOutcomeVerificationService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.MessageQueue](i),
		), nil
	}),
	do.Bind[*OutcomeVerificationService, rez.OutcomeVerificationService](),

	do.Lazy(func(i do.Injector) (*EnvironmentResolutionService, error) {
		return NewEnvironmentResolutionService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
		), nil
	}),
	do.Bind[*EnvironmentResolutionService, rez.EnvironmentResolver](),

	do.Lazy(func(i do.Injector) (*TenantService, error) {
		return NewTenantService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
		), nil
	}),
	do.Bind[*TenantService, rez.TenantService](),

	do.Lazy(func(i do.Injector) (*UserService, error) {
		return NewUserService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*UserService, rez.UserService](),

	do.Lazy(func(i do.Injector) (*TeamService, error) {
		return NewTeamService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*TeamService, rez.TeamService](),

	do.Lazy(func(i do.Injector) (*EventsService, error) {
		return NewEventsService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.SituationService](i),
		)
	}),
	do.Bind[*EventsService, rez.EventsService](),

	do.Lazy(func(i do.Injector) (*AuthSessionService, error) {
		mcpResource, resourceErr := do.MustInvoke[rez.Config](i).App.McpResourceUri()
		if resourceErr != nil {
			return nil, resourceErr
		}
		return NewAuthSessionService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.OrganizationService](i),
			do.MustInvoke[rez.UserService](i),
			do.MustInvoke[rez.Clock](i),
			mcpResource,
		)
	}),
	do.Bind[*AuthSessionService, rez.AuthSessionService](),

	do.Lazy(func(i do.Injector) (*IncidentDetailsService, error) {
		return NewIncidentDetailsService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.SituationService](i),
			do.MustInvoke[rez.RetrospectiveService](i),
		)
	}),
	do.Bind[*IncidentDetailsService, rez.IncidentDetailsService](),

	do.Lazy(func(i do.Injector) (*IncidentManagementService, error) {
		return NewIncidentManagementService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.OrganizationService](i),
			do.MustInvoke[rez.SituationService](i),
			do.MustInvoke[rez.RetrospectiveService](i),
			do.MustInvoke[rez.IncidentDetailsService](i),
			do.MustInvoke[rez.SystemAnalysisService](i),
		)
	}),
	do.Bind[*IncidentManagementService, rez.IncidentManagementService](),

	do.Lazy(func(i do.Injector) (*OncallRostersService, error) {
		return NewOncallRostersService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*OncallRostersService, rez.OncallRostersService](),

	do.Lazy(func(i do.Injector) (*OncallShiftsService, error) {
		return NewOncallShiftsService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.IntegrationService](i),
		)
	}),
	do.Bind[*OncallShiftsService, rez.OncallShiftsService](),

	do.Lazy(func(i do.Injector) (*OncallMetricsService, error) {
		return NewOncallMetricsService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.OncallShiftsService](i),
		)
	}),
	do.Bind[*OncallMetricsService, rez.OncallMetricsService](),

	do.Lazy(func(i do.Injector) (*KnowledgeGraphQueryService, error) {
		return NewKnowledgeGraphQueryService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*KnowledgeGraphQueryService, rez.KnowledgeGraphQueryService](),

	do.Lazy(func(i do.Injector) (*KnowledgeEntityAliasService, error) {
		return NewKnowledgeEntityAliasService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[*integrations.Registry](i),
		)
	}),
	do.Bind[*KnowledgeEntityAliasService, rez.KnowledgeEntityAliasService](),

	do.Lazy(func(i do.Injector) (*KnowledgeGraphIngestionService, error) {
		return NewKnowledgeGraphIngestionService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.SituationObservationService](i),
			do.MustInvoke[rez.ChangePointService](i),
		)
	}),
	do.Bind[*KnowledgeGraphIngestionService, rez.KnowledgeGraphIngestionService](),

	do.Lazy(func(i do.Injector) (*KnowledgeProposalService, error) {
		return NewKnowledgeProposalService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.KnowledgeGraphIngestionService](i),
			do.MustInvoke[rez.KnowledgeEntityAliasService](i),
			do.MustInvoke[*integrations.Registry](i),
		)
	}),
	do.Bind[*KnowledgeProposalService, rez.KnowledgeProposalService](),

	do.Lazy(func(i do.Injector) (*SituationBriefService, error) {
		return NewSituationBriefService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.ChangePointService](i),
			do.MustInvoke[rez.KnowledgeProposalService](i),
			do.MustInvoke[rez.IntegrationService](i),
			do.MustInvoke[rez.SituationService](i),
			do.MustInvoke[rez.InvestigationOutputService](i),
			do.MustInvoke[rez.OperationalLearningService](i),
			do.MustInvoke[rez.KnowledgeGraphQueryService](i),
		)
	}),
	do.Bind[*SituationBriefService, rez.SituationBriefService](),

	do.Lazy(func(i do.Injector) (*IncidentBriefService, error) {
		return NewIncidentBriefService(
			do.MustInvoke[rez.IncidentDetailsService](i),
			do.MustInvoke[rez.SituationBriefService](i),
			do.MustInvoke[rez.OutcomeVerificationService](i),
			do.MustInvoke[rez.WatchService](i),
			do.MustInvoke[rez.OperationalLearningService](i),
		), nil
	}),
	do.Bind[*IncidentBriefService, rez.IncidentBriefService](),

	do.Lazy(func(i do.Injector) (*SystemAnalysisService, error) {
		return NewSystemAnalysisService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*SystemAnalysisService, rez.SystemAnalysisService](),

	do.Lazy(func(i do.Injector) (*DebriefService, error) {
		return NewDebriefService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
		)
	}),
	do.Bind[*DebriefService, rez.DebriefService](),

	do.Lazy(func(i do.Injector) (*RetrospectiveService, error) {
		return NewRetrospectiveService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
		)
	}),
	do.Bind[*RetrospectiveService, rez.RetrospectiveService](),

	do.Lazy(func(i do.Injector) (*RetrospectiveDraftService, error) {
		return NewRetrospectiveDraftService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.IncidentBriefService](i),
			do.MustInvoke[rez.OperationalLearningService](i),
		), nil
	}),
	do.Bind[*RetrospectiveDraftService, rez.RetrospectiveDraftService](),

	do.Lazy(func(i do.Injector) (*InboxService, error) {
		return NewInboxService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*InboxService, rez.InboxService](),

	do.Lazy(func(i do.Injector) (*TaskService, error) {
		return NewTaskService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*TaskService, rez.TaskService](),

	do.Lazy(func(i do.Injector) (*DiscussionService, error) {
		return NewDiscussionService(do.MustInvoke[rez.Database](i)), nil
	}),
	do.Bind[*DiscussionService, rez.DiscussionService](),

	do.Lazy(func(i do.Injector) (*AlertService, error) {
		return NewAlertService(
			do.MustInvoke[rez.Config](i).Alerts,
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.SituationObservationService](i),
		)
	}),
	do.Bind[*AlertService, rez.AlertService](),

	do.Lazy(func(i do.Injector) (*SituationObservationService, error) {
		return NewSituationObservationService(
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.JobService](i),
		), nil
	}),
	do.Bind[*SituationObservationService, rez.SituationObservationService](),

	do.Lazy(func(i do.Injector) (*PlaybookService, error) {
		return NewPlaybookService(do.MustInvoke[rez.Database](i))
	}),
	do.Bind[*PlaybookService, rez.PlaybookService](),

	do.Lazy(func(i do.Injector) (*DocumentsService, error) {
		return NewDocumentsService(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.TeamService](i),
		)
	}),
	do.Bind[*DocumentsService, rez.DocumentsService](),

	do.Lazy(func(i do.Injector) (*AiAgentSessionService, error) {
		return NewAiAgentSessionService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.MessageQueue](i),
		)
	}),
	do.Bind[*AiAgentSessionService, rez.AiAgentSessionService](),

	do.Lazy(func(i do.Injector) (*ProviderReadService, error) {
		return NewProviderReadService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
		), nil
	}),
	do.Bind[*ProviderReadService, rez.ProviderReadService](),

	do.Lazy(func(i do.Injector) (*SituationService, error) {
		return NewSituationService(
			do.MustInvoke[rez.SituationsConfig](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.InvestigationService](i),
			do.MustInvoke[rez.AiAgentSessionService](i),
			do.MustInvoke[rez.SystemAnalysisService](i),
			do.MustInvoke[rez.KnowledgeGraphQueryService](i),
			do.MustInvoke[rezai.JudgeSituationCandidateWorkflow](i),
			do.MustInvoke[[]rez.SituationObservationSource](i),
		)
	}),
	do.Bind[*SituationService, rez.SituationService](),

	do.Lazy(func(i do.Injector) (*InvestigationService, error) {
		return NewInvestigationService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.AiAgentSessionService](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.SystemAnalysisService](i),
		), nil
	}),
	do.Bind[*InvestigationService, rez.InvestigationService](),
	do.Bind[*InvestigationService, rez.InvestigationOutputService](),

	do.Lazy(func(i do.Injector) (*SituationNoticeService, error) {
		return NewSituationNoticeService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[frontend.Links](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.SituationBriefService](i),
			do.MustInvoke[rez.InvestigationOutputService](i),
			do.MustInvoke[rez.InvestigationService](i),
			do.MustInvoke[rez.IntegrationService](i),
			do.MustInvoke[rez.OrganizationService](i),
		), nil
	}),
	do.Bind[*SituationNoticeService, rez.SituationNoticeService](),

	do.Lazy(func(i do.Injector) (*OperationalLearningService, error) {
		return NewOperationalLearningService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.KnowledgeGraphQueryService](i),
		), nil
	}),
	do.Bind[*OperationalLearningService, rez.OperationalLearningService](),

	do.Lazy(func(i do.Injector) (*AgentAccessTokenService, error) {
		return NewAgentAccessTokenService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
		)
	}),
	do.Bind[*AgentAccessTokenService, rez.AgentAccessTokenService](),

	do.Lazy(func(i do.Injector) (*LearningExtractionService, error) {
		return NewLearningExtractionService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.Clock](i),
			do.MustInvoke[rez.JobService](i),
			do.MustInvoke[rez.AiAgentSessionService](i),
			do.MustInvoke[rez.OperationalLearningService](i),
			do.MustInvoke[rez.OutcomeVerificationService](i),
			do.MustInvoke[rez.SituationService](i),
		), nil
	}),
	do.Bind[*LearningExtractionService, rez.LearningExtractionService](),

	do.Lazy(func(i do.Injector) (*SystemHazardService, error) {
		return NewSystemHazardService(
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.KnowledgeGraphIngestionService](i),
		)
	}),
	do.Bind[*SystemHazardService, rez.SystemHazardService](),

	do.Lazy(func(i do.Injector) (JobWorkers, error) {
		invokeAgentTurn, turnErr := NewInvokeAgentTurnWorker(
			do.MustInvoke[rez.Config](i).AI,
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.AiAgentCatalogue](i),
			do.MustInvoke[rez.AiAgentSessionService](i),
		)
		if turnErr != nil {
			return nil, turnErr
		}
		syncIntegrationEvents, syncErr := NewIntegrationEventsSyncWorker(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.IntegrationService](i),
			do.MustInvoke[*integrations.Registry](i),
			do.MustInvoke[rez.ProviderEventPipelineService](i),
		)
		if syncErr != nil {
			return nil, syncErr
		}

		workers := JobWorkers{
			jobs.DefineWorker[jobs.InvokeAgentTurn](invokeAgentTurn),
			jobs.DefineWorker[jobs.SyncIntegrationSourceEvents](syncIntegrationEvents),
			NewSendReviewRequestMessageWorker(
				do.MustInvoke[rez.Database](i),
				do.MustInvoke[frontend.Links](i),
				do.MustInvoke[rez.IntegrationService](i),
			),
		}
		for _, provider := range []jobs.WorkerProvider{
			do.MustInvoke[*AiAgentSessionService](i),
			do.MustInvoke[*AlertService](i),
			do.MustInvoke[*AuthSessionService](i),
			do.MustInvoke[*DeploymentAttributionService](i),
			do.MustInvoke[*EntityHealthService](i),
			do.MustInvoke[*WatchService](i),
			do.MustInvoke[*IntegrationsService](i),
			do.MustInvoke[*InvestigationService](i),
			do.MustInvoke[*LearningExtractionService](i),
			do.MustInvoke[*OncallMetricsService](i),
			do.MustInvoke[*OncallShiftsService](i),
			do.MustInvoke[*OutcomeVerificationService](i),
			do.MustInvoke[*ProviderEventPipelineService](i),
			do.MustInvoke[*SituationNoticeService](i),
			do.MustInvoke[*SituationService](i),
		} {
			workers = append(workers, provider.JobWorkers()...)
		}
		return workers, nil
	}),

	do.Lazy(func(i do.Injector) (MessageHandlers, error) {
		var handlers MessageHandlers
		handlers = append(handlers, do.MustInvoke[*WatchService](i).MessageHandlers()...)
		handlers = append(handlers, do.MustInvoke[*InvestigationService](i).MessageHandlers()...)
		handlers = append(handlers, do.MustInvoke[*LearningExtractionService](i).MessageHandlers()...)
		handlers = append(handlers, do.MustInvoke[*SituationNoticeService](i).MessageHandlers()...)
		handlers = append(handlers, do.MustInvoke[*SituationService](i).MessageHandlers()...)
		return handlers, nil
	}),
)
