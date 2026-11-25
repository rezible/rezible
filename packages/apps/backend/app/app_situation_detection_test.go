package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/firebase/genkit/go/ai"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
)

func (s *BackendSuite) TestSituationDetection() {
	ah := s.newAppHarness(appTestOptions{ModelAction: incidentalInvestigationModel})
	ctx, owner := ah.NewIdentity("Responder")
	requestCtx := s.T().Context()
	api := ah.API(owner)
	listSituations := api.Operation[oapiv1.ListSituationsRequest, oapiv1.ListSituationsResponse](oapiv1.ListSituations)
	situation := func() oapiv1.SituationSummary {
		response := listSituations.Call(requestCtx, oapiv1.ListSituationsRequest{})
		s.Require().Len(response.Body.Data, 1)
		return response.Body.Data[0]
	}
	firedAt := ah.clock.Now()
	// deliver ingests a notification of the definition's alert about the checkout service and settles the work
	// it triggers.
	deliver := func(definition string, resolved bool) {
		ah.IngestNow(ctx, s.demoAlertEvent(ctx, ah, definition, firedAt, ah.clock.Now(), resolved))
	}

	// A firing alert about a service starts a candidate.
	deliver("checkout-errors", false)
	candidate := situation()
	s.Equal("candidate", candidate.Attributes.Stage)
	s.Equal(1, candidate.Attributes.ObservationCount)

	// A firing alert from a second definition on the same service joins it.
	deliver("checkout-latency", false)
	joined := situation()
	s.Equal(candidate.Id, joined.Id)
	s.Equal("candidate", joined.Attributes.Stage)
	s.Equal(2, joined.Attributes.ObservationCount)

	// Once the collection window has passed, its deadline evaluation raises it on breadth.
	ah.clock.Advance(situations.CollectionWindow)
	ah.Settle(ctx)
	raised := situation()
	s.Equal("raised", raised.Attributes.Stage)
	getSituation := api.Operation[oapiv1.GetSituationRequest, oapiv1.GetSituationResponse](oapiv1.GetSituation)
	detail := getSituation.Call(requestCtx, oapiv1.GetSituationRequest{PathId: raised.Id.String()}).Body.Data
	s.Require().NotNil(detail.Attributes.LatestJudgment)
	s.Equal([]string{"breadth"}, detail.Attributes.LatestJudgment.CitedReasons)

	// Raising starts an investigation. Settling ran its turns, and any failed attempt would have failed it.
	s.NotNil(raised.Attributes.InvestigationId)

	// Both alerts resolve. Their episodes close after the flap grace, and the situation after the quiet period.
	deliver("checkout-errors", true)
	deliver("checkout-latency", true)
	ah.clock.Advance(s.Config().Alerts.FlapGrace)
	ah.Settle(ctx)
	s.Equal("raised", situation().Attributes.Stage, "the quiet period has not passed")

	ah.clock.Advance(situations.SituationQuietPeriod)
	ah.Settle(ctx)
	closed := situation()
	s.Equal("closed", closed.Attributes.Stage)
	s.Require().NotNil(closed.Attributes.CloseReason)
	s.Equal("stabilized", *closed.Attributes.CloseReason)
}

// demoAlertEvent is a demo provider notification of the definition's alert about the checkout service, in the
// tenant's production environment. The alert fired at firedAt; a resolved notification ends it when delivered.
func (s *BackendSuite) demoAlertEvent(ctx context.Context, ah *appHarness, definition string, firedAt, deliveredAt time.Time, resolved bool) rez.ProviderEvent {
	productionID := s.ProductionEnvironmentID(ctx, ah.database)
	envScope := rez.EventEnvironmentScope{
		Resolved: &rez.ResolvedEnvironmentScope{
			EnvironmentID: productionID,
			WatchMode:     environment.WatchModeWatched,
		},
	}
	return s.demoServiceAlertEvent("Checkout", definition, envScope, firedAt, deliveredAt, resolved)
}

// demoServiceAlertEvent is a demo provider notification of the definition's alert about the named service.
func (s *BackendSuite) demoServiceAlertEvent(service, definition string, envScope rez.EventEnvironmentScope, firedAt, deliveredAt time.Time, resolved bool) rez.ProviderEvent {
	serviceKey := strings.ToLower(service)
	observed := projections.EntityObservation{
		Ref: rez.ProviderResourceRef{
			Provider:          "demo",
			ProviderNamespace: "app-test",
			ResourceRef:       "demo:component:" + serviceKey,
		},
		Category:    kne.CategoryContainer,
		Kind:        "service",
		DisplayName: service,
	}
	state := projections.AlertStateFiring
	if resolved {
		state = projections.AlertStateResolved
	}
	ref := definition + "-" + state
	payload := map[string]any{
		"definition_ref":    definition,
		"title":             definition,
		"state":             state,
		"instance_id":       serviceKey,
		"severity":          "critical",
		"started_at":        firedAt,
		"occurred_at":       deliveredAt,
		"notification_ref":  ref,
		"observed_entities": []projections.EntityObservation{observed},
		"environment_scope": envScope,
	}
	if resolved {
		payload["ended_at"] = deliveredAt
	}
	attributes, encodeErr := json.Marshal(payload)
	s.Require().NoError(encodeErr, "encode demo alert")
	return rez.ProviderEvent{
		Provider:            "demo",
		ProviderNamespace:   "app-test",
		ProviderEventSource: "alerts",
		ProviderEventRef:    ref,
		ReceivedAt:          deliveredAt,
		Attributes:          attributes,
	}
}

// Detection permits incidental investigation turns without scripting investigation outputs.
func incidentalInvestigationModel(context.Context, *ai.ModelRequest, any, ai.ModelStreamCallback) (*ai.ModelResponse, error) {
	return &ai.ModelResponse{
		Message:      ai.NewModelTextMessage("Recorded."),
		FinishReason: ai.FinishReasonStop,
	}, nil
}
