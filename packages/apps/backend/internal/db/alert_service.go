package db

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ald "github.com/rezible/rezible/ent/alertdefinition"
	ale "github.com/rezible/rezible/ent/alertepisode"
	alf "github.com/rezible/rezible/ent/alertfeedback"
	ali "github.com/rezible/rezible/ent/alertinstance"
	nev "github.com/rezible/rezible/ent/normalizedevent"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
)

// alertServiceMatchWindow is how far back SummarizeAlertServiceMatches reads.
const alertServiceMatchWindow = 24 * time.Hour

type AlertService struct {
	cfg          rez.AlertsConfig
	db           rez.Database
	jobs         rez.JobService
	observations rez.SituationObservationService
	clock        rez.Clock
}

func NewAlertService(cfg rez.AlertsConfig, clock rez.Clock, db rez.Database, js rez.JobService, observations rez.SituationObservationService) (*AlertService, error) {
	s := &AlertService{
		cfg:          cfg,
		clock:        clock,
		db:           db,
		jobs:         js,
		observations: observations,
	}

	return s, nil
}

func (s *AlertService) ListAlerts(ctx context.Context, params rez.ListAlertsParams) (*ent.ListResult[ent.AlertDefinition], error) {
	query := s.db.Client(ctx).AlertDefinition.Query().
		WithObservationSource().
		Order(ald.ByID(params.GetOrder()))
	if search := strings.TrimSpace(params.Search); search != "" {
		query.Where(ald.TitleContainsFold(search))
	}
	if params.AttentionLevel != "" {
		query.Where(ald.HasObservationSourceWith(obsrc.AttentionLevelEQ(params.AttentionLevel)))
	}
	return ent.DoListQuery[ent.AlertDefinition, *ent.AlertDefinitionQuery](ctx, query, params.ListParams)
}

func (s *AlertService) GetAlert(ctx context.Context, id uuid.UUID) (*ent.AlertDefinition, error) {
	return s.db.Client(ctx).AlertDefinition.Query().
		Where(ald.ID(id)).
		WithObservationSource().
		Only(ctx)
}

func (s *AlertService) GetAlertEpisode(ctx context.Context, id uuid.UUID) (*ent.AlertEpisode, error) {
	return s.db.Client(ctx).AlertEpisode.Query().
		Where(ale.ID(id)).
		WithAlertDefinition(func(query *ent.AlertDefinitionQuery) {
			query.WithObservationSource()
		}).
		WithInstances(func(query *ent.AlertInstanceQuery) {
			query.Order(ali.ByFiredAt(), ali.ByID())
		}).
		Only(ctx)
}

func (s *AlertService) GetAlertInstance(ctx context.Context, id uuid.UUID) (*ent.AlertInstance, error) {
	return s.db.Client(ctx).AlertInstance.Query().
		Where(ali.ID(id)).
		WithEpisode(func(query *ent.AlertEpisodeQuery) {
			query.WithAlertDefinition()
		}).
		Only(ctx)
}

// GetAlertMetrics counts the alert's instances that fired in [From, To) and the feedback on them.
// Interrupts and incidents have no source and are 0.
func (s *AlertService) GetAlertMetrics(ctx context.Context, params rez.GetAlertMetricsParams) (*ent.AlertMetrics, error) {
	if !params.From.Before(params.To) {
		return nil, errs.New(errs.CodeInvalidInput, "The start of the window must be before its end.")
	}
	client := s.db.Client(ctx)
	inWindow := []predicate.AlertInstance{
		ali.HasEpisodeWith(ale.AlertDefinitionID(params.AlertId)),
		ali.FiredAtGTE(params.From),
		ali.FiredAtLT(params.To),
	}

	triggers, countErr := client.AlertInstance.Query().
		Where(inWindow...).
		Count(ctx)
	if countErr != nil {
		return nil, fmt.Errorf("count alert instances: %w", countErr)
	}

	queryFeedback := client.AlertFeedback.Query().
		Where(alf.HasAlertInstanceWith(inWindow...))
	feedback, feedbackErr := queryFeedback.All(ctx)
	if feedbackErr != nil {
		return nil, fmt.Errorf("query alert feedback: %w", feedbackErr)
	}

	metrics := &ent.AlertMetrics{
		EventCount:    triggers,
		FeedbackCount: len(feedback),
	}
	for _, fb := range feedback {
		if fb.Actionable {
			metrics.FeedbackActionable++
		}
		switch fb.Accurate {
		case alf.AccurateYes:
			metrics.FeedbackAccurate++
		case alf.AccurateUnknown:
			metrics.FeedbackAccurateUnknown++
		}
		if fb.DocumentationAvailable {
			metrics.FeedbackDocsAvailable++
		}
		if fb.DocumentationNeedsUpdate {
			metrics.FeedbackDocsNeedUpdate++
		}
	}
	return metrics, nil
}

func (s *AlertService) SummarizeAlertServiceMatches(ctx context.Context, integrationID uuid.UUID) (*rez.AlertServiceMatchSummary, error) {
	now := s.clock.Now()
	since := now.Add(-alertServiceMatchWindow)
	queryNotifications := s.db.Client(ctx).NormalizedEvent.Query().
		Where(
			nev.IntegrationID(integrationID),
			nev.Kind(projections.KindAlertInstance),
			nev.ReceivedAtGTE(since),
			nev.ReceivedAtLTE(now),
		).
		Order(ent.Desc(nev.FieldReceivedAt), ent.Desc(nev.FieldID))
	notifications, queryErr := queryNotifications.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query alert notifications: %w", queryErr)
	}

	// Each alert counts once, by fingerprint, and its newest notification decides.
	summary := &rez.AlertServiceMatchSummary{Since: since, UnmatchedLabels: []rez.AlertLabelCount{}}
	counted := mapset.NewThreadUnsafeSet[string]()
	labelCounts := make(map[string]int)
	for _, notification := range notifications {
		alert, decodeErr := projections.DecodeAlertInstanceEvent(notification)
		if decodeErr != nil {
			return nil, fmt.Errorf("decode alert notification %s: %w", notification.ID, decodeErr)
		}
		if !counted.Add(alert.Attributes.InstanceID) {
			continue
		}
		summary.Alerts++
		namesService := slices.ContainsFunc(alert.Attributes.ObservedEntities, func(observed projections.EntityObservation) bool {
			return knowledgegraph.IsService(observed.Category, observed.Kind)
		})
		if namesService {
			summary.WithService++
			continue
		}
		for name := range alert.Attributes.Labels {
			labelCounts[name]++
		}
	}
	for name, alerts := range labelCounts {
		summary.UnmatchedLabels = append(summary.UnmatchedLabels, rez.AlertLabelCount{Name: name, Alerts: alerts})
	}
	slices.SortFunc(summary.UnmatchedLabels, func(a, b rez.AlertLabelCount) int {
		if a.Alerts != b.Alerts {
			return b.Alerts - a.Alerts
		}
		return strings.Compare(a.Name, b.Name)
	})
	return summary, nil
}

// lockAlertDefinition loads a definition with a row lock. Every write to a definition's windows, episodes and settings
// happens under it, so a definition changes one notification or setting at a time. It is the first lock
// taken in its transaction.
func (s *AlertService) lockAlertDefinition(ctx context.Context, where predicate.AlertDefinition) (*ent.AlertDefinition, error) {
	return s.db.Client(ctx).AlertDefinition.Query().
		Where(where).
		ForUpdate().
		Only(ctx)
}

func (s *AlertService) SetAlertIdentityGroupLabels(ctx context.Context, id uuid.UUID, labels []string) (*ent.AlertDefinition, error) {
	normalized := make([]string, 0, len(labels))
	seen := mapset.NewSet[string]()
	for _, label := range labels {
		label = strings.TrimSpace(label)
		if label != "" && seen.Add(label) {
			normalized = append(normalized, label)
		}
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.AlertDefinition, error) {
		definition, lockErr := s.lockAlertDefinition(ctx, ald.ID(id))
		if lockErr != nil {
			return nil, fmt.Errorf("lock alert definition: %w", lockErr)
		}
		update := tx.AlertDefinition.UpdateOne(definition)
		if len(normalized) == 0 {
			update.ClearIdentityGroupLabels()
		} else {
			update.SetIdentityGroupLabels(normalized)
		}
		if updateErr := update.Exec(ctx); updateErr != nil {
			return nil, fmt.Errorf("update alert identity group labels: %w", updateErr)
		}
		return s.GetAlert(ctx, id)
	})
}
