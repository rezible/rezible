package v1

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/openapi"
)

const VersionPrefix = "/v1"

type (
	Handler interface {
		SecurityProvider

		UserSessionsHandler
		OrganizationsHandler
		EnvironmentsHandler
		WatchesHandler
		UsersHandler
		TeamsHandler
		IntegrationsHandler
		AiHandler

		OncallMetricsHandler

		KnowledgeGraphHandler
		EntityHealthHandler
		OperationalLearningsHandler
		SystemAnalysisHandler
		SituationsHandler
		InvestigationsHandler

		IncidentsHandler
		IncidentMetadataHandler
		IncidentDebriefsHandler

		DocumentsHandler
		RetrospectivesHandler

		TasksHandler

		PlaybooksHandler
		MeetingsHandler

		EventsHandler
		EventAnnotationsHandler
		ChangesHandler

		AlertsHandler
		ObservationSourcesHandler
		DiscussionHandler

		OncallRostersHandler
		OncallShiftsHandler
	}

	operations struct{ Handler }

	API openapi.API

	ServerAPI struct {
		openapi.API
	}
)

var _ API = (*ServerAPI)(nil)

func makeConfig() openapi.Config {
	cfg := huma.DefaultConfig("Rezible API", "0.0.1")
	cfg.DocsPath = ""
	cfg.OpenAPIPath = "/openapi"
	cfg.Servers = []*huma.Server{
		//{
		//	URL:         "https://app.dev.rezible.com/api/v1",
		//	Description: "Local Development",
		//},
	}
	cfg.Info.Description = "Rezible API"
	cfg.Security = DefaultOperationSecurityMethodOptions
	cfg.Components.SecuritySchemes = MethodSecuritySchemes()

	return cfg
}

// MakeApi builds the API. Operations of unfinished features answer 404 unless enableUnfinished is set.
func MakeApi(h Handler, enableUnfinished bool) *ServerAPI {
	o := operations{Handler: h}

	api := humago.NewWithPrefix(http.NewServeMux(), VersionPrefix, makeConfig())
	// Span naming runs before security, so a rejected request's span is named. Metrics run after it, so
	// rejected requests are not counted.
	api.UseMiddleware(nameOperationSpan)
	if !enableUnfinished {
		// Before security, so an unfinished operation is not found whoever asks.
		api.UseMiddleware(makeUnfinishedOperationsMiddleware(api))
	}
	api.UseMiddleware(makeRequestMethodSecurityMiddleware(api, o, humago.Unwrap))
	api.UseMiddleware(makeMetricsMiddleware())

	autoRegisterEnumAliases(api, o)
	huma.AutoRegister(api, o)

	return &ServerAPI{API: api}
}

func makeUnhandledApi() *ServerAPI {
	return MakeApi(operations{}, false)
}

const unfinishedOperationMetadataKey = "unfinished"

// unfinished returns api for registering the operations of a feature that is not finished. They stay in
// the contract, and answer 404 unless unfinished features are enabled.
func unfinished(api huma.API) huma.API {
	group := huma.NewGroup(api)
	group.UseSimpleModifier(func(op *huma.Operation) {
		if op.Metadata == nil {
			op.Metadata = map[string]any{}
		}
		op.Metadata[unfinishedOperationMetadataKey] = true
	})
	return group
}

func makeUnfinishedOperationsMiddleware(api openapi.API) openapi.Middleware {
	return func(c huma.Context, next func(huma.Context)) {
		if c.Operation().Metadata[unfinishedOperationMetadataKey] != true {
			next(c)
			return
		}
		notFound := Error(c.Context(), "unfinished operation", errs.ErrNotFound)
		if writeErr := huma.WriteErr(api, c, http.StatusNotFound, "", notFound); writeErr != nil {
			slog.ErrorContext(c.Context(), "failed to write api error response", "error", writeErr)
		}
	}
}

type SpecFormat string

const (
	SpecFormatJSON SpecFormat = "json"
	SpecFormatYAML SpecFormat = "yaml"
)

func encodeSpec(f SpecFormat, spec *openapi.OpenAPI) ([]byte, error) {
	switch f {
	case SpecFormatJSON:
		return spec.MarshalJSON()
	case SpecFormatYAML:
		return spec.YAML()
	default:
		return nil, fmt.Errorf("invalid spec format")
	}
}

func GetEncodedSpec(f SpecFormat) ([]byte, error) {
	return encodeSpec(f, makeUnhandledApi().OpenAPI())
}
