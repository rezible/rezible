package apiv1

import (
	rez "github.com/rezible/rezible"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*oapiv1.AuthSessionCookie, error) {
		return oapiv1.NewAppAuthSessionCookie(do.MustInvoke[rez.Config](i).App.FrontendApiPath), nil
	}),
	do.Bind[*oapiv1.AuthSessionCookie, rez.AppAuthSessionCookie](),

	do.Lazy(func(i do.Injector) (*SecurityProvider, error) {
		return NewRequestSecurityProvider(
			do.MustInvoke[rez.AuthSessionService](i),
			do.MustInvoke[rez.AppAuthSessionCookie](i),
		), nil
	}),
	do.Bind[*SecurityProvider, oapiv1.SecurityProvider](),
	do.Bind[*SecurityProvider, rez.HttpRequestAuthenticator](),

	do.Lazy(func(i do.Injector) (*Handler, error) {
		return NewHandler(
			do.MustInvoke[oapiv1.SecurityProvider](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.AiAgentCatalogue](i),
			do.MustInvoke[rez.AiAgentSessionService](i),
			do.MustInvoke[rez.MessageQueue](i),
			do.MustInvoke[rez.ShutdownSignal](i),
			do.MustInvoke[rez.AlertService](i),
			do.MustInvoke[rez.OrganizationService](i),
			do.MustInvoke[rez.EnvironmentService](i),
			do.MustInvoke[rez.AutoWatchDefinitionService](i),
			do.MustInvoke[rez.WatchService](i),
			do.MustInvoke[rez.UserService](i),
			do.MustInvoke[rez.DocumentsService](i),
			do.MustInvoke[rez.DebriefService](i),
			do.MustInvoke[rez.IncidentDetailsService](i),
			do.MustInvoke[rez.IncidentManagementService](i),
			do.MustInvoke[rez.IntegrationService](i),
			do.MustInvoke[rez.InvestigationService](i),
			do.MustInvoke[rez.InvestigationOutputService](i),
			do.MustInvoke[rez.EventsService](i),
			do.MustInvoke[rez.ChangePointService](i),
			do.MustInvoke[rez.ChangeProposalService](i),
			do.MustInvoke[rez.OncallRostersService](i),
			do.MustInvoke[rez.OncallShiftsService](i),
			do.MustInvoke[rez.OncallMetricsService](i),
			do.MustInvoke[rez.PlaybookService](i),
			do.MustInvoke[rez.RetrospectiveService](i),
			do.MustInvoke[rez.RetrospectiveDraftService](i),
			do.MustInvoke[rez.TaskService](i),
			do.MustInvoke[rez.DiscussionService](i),
			do.MustInvoke[rez.SystemAnalysisService](i),
			do.MustInvoke[rez.KnowledgeGraphQueryService](i),
			do.MustInvoke[rez.EntityHealthService](i),
			do.MustInvoke[rez.KnowledgeEntityAliasService](i),
			do.MustInvoke[rez.KnowledgeProposalService](i),
			do.MustInvoke[rez.SituationService](i),
			do.MustInvoke[rez.SituationBriefService](i),
			do.MustInvoke[rez.IncidentBriefService](i),
			do.MustInvoke[rez.SituationNoticeService](i),
			do.MustInvoke[rez.InboxService](i),
			do.MustInvoke[rez.OperationalLearningService](i),
			do.MustInvoke[rez.OutcomeVerificationService](i),
			do.MustInvoke[rez.AgentAccessTokenService](i),
		), nil
	}),
	do.Bind[*Handler, oapiv1.Handler](),

	do.Lazy(func(i do.Injector) (*oapiv1.ServerAPI, error) {
		return oapiv1.MakeApi(
			do.MustInvoke[oapiv1.Handler](i),
			do.MustInvoke[rez.Config](i).App.EnableUnfinishedFeatures,
		), nil
	}),
	do.Bind[*oapiv1.ServerAPI, oapiv1.API](),
)
