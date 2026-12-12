package demoprovider

import (
	rez "github.com/rezible/rezible"
	"github.com/samber/do/v2"
)

var Package = do.Package(
	do.Lazy(func(i do.Injector) (*Integration, error) {
		return MakeIntegration(
			do.MustInvoke[rez.Config](i),
			do.MustInvoke[rez.ProviderEventPipelineService](i),
			do.MustInvoke[rez.EnvironmentResolver](i),
		)
	}),

	do.Lazy(func(i do.Injector) (*Seeder, error) {
		return NewSeeder(
			do.MustInvoke[rez.IntegrationService](i),
			do.MustInvoke[rez.Database](i),
			do.MustInvoke[rez.KnowledgeGraphQueryService](i),
			do.MustInvoke[rez.OrganizationService](i),
			do.MustInvoke[rez.IncidentDetailsService](i),
			do.MustInvoke[rez.IncidentManagementService](i),
			do.MustInvoke[rez.RetrospectiveService](i),
			do.MustInvoke[rez.SystemAnalysisService](i),
			do.MustInvoke[rez.EventsService](i),
			do.MustInvoke[rez.SituationService](i),
			do.MustInvoke[ObservationProcessor](i),
			do.MustInvoke[rez.ProviderEventIngester](i),
			do.MustInvoke[rez.EnvironmentResolver](i),
			do.MustInvoke[rez.AutoWatchDefinitionService](i),
			do.MustInvoke[rez.WatchService](i),
			do.MustInvoke[rez.OperationalLearningService](i),
		), nil
	}),
)
