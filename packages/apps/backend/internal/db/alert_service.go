package db

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ald "github.com/rezible/rezible/ent/alertdefinition"
	ale "github.com/rezible/rezible/ent/alertepisode"
	ali "github.com/rezible/rezible/ent/alertinstance"
	nev "github.com/rezible/rezible/ent/normalizedevent"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	ssa "github.com/rezible/rezible/ent/situationsignalattention"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
)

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
		WithSituationSignalAttention().
		Order(ald.ByID(params.GetOrder()))
	if search := strings.TrimSpace(params.Search); search != "" {
		query.Where(ald.TitleContainsFold(search))
	}
	switch params.AttentionLevel {
	case "":
	case ssa.LevelDefault:
		query.Where(ald.Or(
			ald.Not(ald.HasSituationSignalAttention()),
			ald.HasSituationSignalAttentionWith(ssa.LevelEQ(ssa.LevelDefault)),
		))
	default:
		query.Where(ald.HasSituationSignalAttentionWith(ssa.LevelEQ(params.AttentionLevel)))
	}
	return ent.DoListQuery[ent.AlertDefinition, *ent.AlertDefinitionQuery](ctx, query, params.ListParams)
}

func (s *AlertService) GetAlert(ctx context.Context, id uuid.UUID) (*ent.AlertDefinition, error) {
	query := s.db.Client(ctx).AlertDefinition.Query().
		Where(ald.ID(id)).
		WithSituationSignalAttention()
	return query.Only(ctx)
}

// ListAlertEpisodes lists episodes by start. With a situation, it lists the episodes the situation
// observes.
func (s *AlertService) ListAlertEpisodes(ctx context.Context, params rez.ListAlertEpisodesParams) (*ent.ListResult[ent.AlertEpisode], error) {
	client := s.db.Client(ctx)
	query := client.AlertEpisode.Query().
		WithAlertDefinition(func(query *ent.AlertDefinitionQuery) {
			query.WithSituationSignalAttention()
		}).
		WithInstances(func(query *ent.AlertInstanceQuery) {
			query.Order(ali.ByFiredAt(), ali.ByID())
		}).
		Order(ale.ByStartedAt(params.GetOrder()), ale.ByID(params.GetOrder()))
	if params.SituationID != uuid.Nil {
		query.Where(ale.HasSituationObservationsWith(sitobs.SituationID(params.SituationID)))
	}
	return ent.DoListQuery[ent.AlertEpisode, *ent.AlertEpisodeQuery](ctx, query, params.ListParams)
}

func (s *AlertService) GetAlertInstance(ctx context.Context, id uuid.UUID) (*ent.AlertInstance, error) {
	query := s.db.Client(ctx).AlertInstance.Query().
		Where(ali.ID(id)).
		WithEpisode(func(query *ent.AlertEpisodeQuery) {
			query.WithAlertDefinition()
		})
	return query.Only(ctx)
}

func (s *AlertService) GetAlertEpisodeMetric(ctx context.Context, episodeID uuid.UUID) (*rez.AlertEpisodeMetric, error) {
	client := s.db.Client(ctx)
	queryEpisode := client.AlertEpisode.Query().
		Where(ale.ID(episodeID)).
		WithAlertDefinition().
		WithInstances(func(query *ent.AlertInstanceQuery) {
			query.WithEvents()
		})
	episode, episodeErr := queryEpisode.Only(ctx)
	if episodeErr != nil {
		return nil, fmt.Errorf("query alert episode: %w", episodeErr)
	}
	metric := &rez.AlertEpisodeMetric{
		AlertName: episode.Edges.AlertDefinition.Title,
		StartedAt: episode.StartedAt,
		ClosedAt:  episode.ClosedAt,
	}
	var eventIDs []uuid.UUID
	for _, window := range episode.Edges.Instances {
		if window.EndedAt == nil {
			metric.FiringLabels = append(metric.FiringLabels, window.Labels)
		}
		for _, link := range window.Edges.Events {
			eventIDs = append(eventIDs, link.EventID)
		}
	}

	queryNewest := client.NormalizedEvent.Query().
		Where(nev.IDIn(eventIDs...)).
		Order(nev.ByOccurredAt(sql.OrderDesc()), nev.ByProviderEventRef(sql.OrderDesc()))
	newest, newestErr := queryNewest.First(ctx)
	if newestErr != nil {
		if ent.IsNotFound(newestErr) {
			return metric, nil
		}
		return nil, fmt.Errorf("query newest alert episode notification: %w", newestErr)
	}
	notification, decodeErr := projections.DecodeAlertInstanceEvent(newest)
	if decodeErr != nil {
		return nil, fmt.Errorf("decode newest alert episode notification: %w", decodeErr)
	}
	metric.Expression = notification.Attributes.Expression
	metric.ExpressionOrigin = notification.Attributes.ExpressionOrigin
	return metric, nil
}

func (s *AlertService) GetAlertMetrics(ctx context.Context, params rez.GetAlertMetricsParams) (*ent.AlertMetrics, error) {
	return &ent.AlertMetrics{}, nil
}

func (s *AlertService) SummarizeAlertServiceMatches(ctx context.Context, integrationID uuid.UUID) (*rez.AlertServiceMatchSummary, error) {
	now := s.clock.Now()
	since := now.Add(-rez.AlertServiceMatchWindow)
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
	lockDefinition := s.db.Client(ctx).AlertDefinition.Query().
		Where(where).
		ForUpdate()
	return lockDefinition.Only(ctx)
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

func (s *AlertService) SetAlertSituationSignalAttention(ctx context.Context, id uuid.UUID, level ssa.Level) (*ent.AlertDefinition, error) {
	if levelErr := ssa.LevelValidator(level); levelErr != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrInvalidInput, levelErr)
	}
	userID, hasUser := execution.GetContext(ctx).UserID()
	if !hasUser {
		return nil, fmt.Errorf("%w: setting situation signal attention requires a user", errs.ErrForbidden)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.AlertDefinition, error) {
		definition, lockErr := s.lockAlertDefinition(ctx, ald.ID(id))
		if lockErr != nil {
			return nil, fmt.Errorf("lock alert definition: %w", lockErr)
		}
		changed := false
		if definition.SituationSignalAttentionID != nil {
			updateAttention := tx.SituationSignalAttention.Update().
				Where(ssa.ID(*definition.SituationSignalAttentionID), ssa.LevelNEQ(level)).
				SetLevel(level).
				SetSetAt(s.clock.Now()).
				SetSetByUserID(userID)
			updated, updateErr := updateAttention.Save(ctx)
			if updateErr != nil {
				return nil, fmt.Errorf("update situation signal attention: %w", updateErr)
			}
			changed = updated > 0
		} else if level != ssa.LevelDefault {
			changed = true
			createAttention := tx.SituationSignalAttention.Create().
				SetLevel(level).
				SetSetAt(s.clock.Now()).
				SetSetByUserID(userID)
			attention, createErr := createAttention.Save(ctx)
			if createErr != nil {
				return nil, fmt.Errorf("create situation signal attention: %w", createErr)
			}
			linkAttention := tx.AlertDefinition.UpdateOne(definition).
				SetSituationSignalAttentionID(attention.ID)
			if linkErr := linkAttention.Exec(ctx); linkErr != nil {
				return nil, fmt.Errorf("link situation signal attention: %w", linkErr)
			}
		}
		if changed {
			if notifyErr := s.notifyUnclosedEpisodesChanged(ctx, definition.ID); notifyErr != nil {
				return nil, notifyErr
			}
		}
		return s.GetAlert(ctx, id)
	})
}

// notifyUnclosedEpisodesChanged tells situations that each of the definition's unclosed episodes changed.
func (s *AlertService) notifyUnclosedEpisodesChanged(ctx context.Context, definitionID uuid.UUID) error {
	queryEpisodes := s.db.Client(ctx).AlertEpisode.Query().
		Where(ale.AlertDefinitionID(definitionID), ale.ClosedAtIsNil()).
		Select(ale.FieldID)
	episodes, queryErr := queryEpisodes.All(ctx)
	if queryErr != nil {
		return fmt.Errorf("query unclosed alert episodes: %w", queryErr)
	}
	for _, episode := range episodes {
		if notifyErr := s.observations.NotifyObservationChanged(ctx, rez.SituationObservationRef{AlertEpisodeID: episode.ID}); notifyErr != nil {
			return fmt.Errorf("notify alert episode changed: %w", notifyErr)
		}
	}
	return nil
}

func (s *AlertService) SituationObservationKind() schematypes.SituationObservationKind {
	return schematypes.SituationObservationKindAlertEpisode
}

// LoadObservations describes the observed alert episodes from their stored state, with their definitions'
// baselines when asked for history.
func (s *AlertService) LoadObservations(ctx context.Context, refs []rez.SituationObservationRef, opts rez.LoadSituationObservationsOptions) ([]rez.SituationObservation, error) {
	alertEpisodeIDs := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		if ref.AlertEpisodeID != uuid.Nil {
			alertEpisodeIDs = append(alertEpisodeIDs, ref.AlertEpisodeID)
		}
	}
	if len(alertEpisodeIDs) == 0 {
		return nil, nil
	}
	queryEpisodes := s.db.Client(ctx).AlertEpisode.Query().
		Where(ale.IDIn(alertEpisodeIDs...)).
		WithAlertDefinition(func(query *ent.AlertDefinitionQuery) {
			query.WithSituationSignalAttention()
		}).
		WithInstances(func(query *ent.AlertInstanceQuery) {
			query.WithEvents(func(query *ent.AlertInstanceEventQuery) {
				query.WithEvent(func(query *ent.NormalizedEventQuery) {
					query.Select(nev.FieldReceivedAt)
				})
			})
		}).
		Order(ale.ByStartedAt(), ale.ByID())
	episodes, queryErr := queryEpisodes.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query alert episodes: %w", queryErr)
	}

	baselines := make(map[uuid.UUID]schematypes.SituationBaselineFacts)
	if opts.History {
		loaded, baselinesErr := s.alertBaselines(ctx, episodes)
		if baselinesErr != nil {
			return nil, baselinesErr
		}
		baselines = loaded
	}

	asOf := s.clock.Now()
	observations := make([]rez.SituationObservation, 0, len(episodes))
	for _, episode := range episodes {
		definition := episode.Edges.AlertDefinition
		windows := newAlertEpisodeState(episode.Edges.Instances)
		facts := windows.facts(asOf)
		facts.Severity = episode.HighestSeverity
		facts.Description = definition.Description
		facts.Definition = definition.Definition
		facts.IdentityGroupLabels = episode.IdentityGroupLabels
		facts.Baseline = baselines[episode.ID]

		attention := ssa.LevelDefault
		var attentionSetAt *time.Time
		if setting := definition.Edges.SituationSignalAttention; setting != nil {
			attention = setting.Level
			attentionSetAt = &setting.SetAt
		}
		var eventIDs []uuid.UUID
		var lastActivityAt time.Time
		for _, window := range windows {
			for _, link := range window.Edges.Events {
				eventIDs = append(eventIDs, link.EventID)
				if receivedAt := link.Edges.Event.ReceivedAt; receivedAt.After(lastActivityAt) {
					lastActivityAt = receivedAt
				}
			}
		}
		slices.SortFunc(eventIDs, func(a, b uuid.UUID) int {
			return bytes.Compare(a[:], b[:])
		})

		observations = append(observations, rez.SituationObservation{
			Ref:                  rez.SituationObservationRef{AlertEpisodeID: episode.ID},
			Title:                definition.Title,
			SourceID:             definition.ID,
			SourceEntityID:       definition.KnowledgeEntityID,
			SignalAttention:      attention,
			SignalAttentionSetAt: attentionSetAt,
			Severity:             episode.HighestSeverity,
			StartedAt:            episode.StartedAt,
			FinishedAt:           episode.ClosedAt,
			Active:               facts.Active,
			LastActivityAt:       lastActivityAt,
			EventIDs:             eventIDs,
			Revision:             len(eventIDs),
			Alert:                &facts,
		})
	}
	return observations, nil
}

// alertBaselines describes, for each episode, how often its definition fired within the novelty window before
// it started and for how long, from the definition's stored episodes.
func (s *AlertService) alertBaselines(ctx context.Context, episodes []*ent.AlertEpisode) (map[uuid.UUID]schematypes.SituationBaselineFacts, error) {
	baselines := make(map[uuid.UUID]schematypes.SituationBaselineFacts, len(episodes))
	if len(episodes) == 0 {
		return baselines, nil
	}
	client := s.db.Client(ctx)
	queryEarliest := client.AlertEpisode.Query().
		Order(ale.ByStartedAt()).
		Select(ale.FieldStartedAt)
	earliest, earliestErr := queryEarliest.First(ctx)
	if earliestErr != nil {
		return nil, fmt.Errorf("query earliest alert episode: %w", earliestErr)
	}

	windows := make([]predicate.AlertEpisode, len(episodes))
	for i, episode := range episodes {
		windows[i] = ale.And(
			ale.AlertDefinitionID(episode.AlertDefinitionID),
			ale.StartedAtGTE(episode.StartedAt.Add(-situations.NoveltyWindow)),
			ale.StartedAtLT(episode.StartedAt),
		)
	}
	queryHistory := client.AlertEpisode.Query().
		Where(ale.Or(windows...)).
		WithInstances()
	history, historyErr := queryHistory.All(ctx)
	if historyErr != nil {
		return nil, fmt.Errorf("query alert definition history: %w", historyErr)
	}

	for _, episode := range episodes {
		baseline := schematypes.SituationBaselineFacts{}
		if age := episode.StartedAt.Sub(earliest.StartedAt); age > 0 {
			baseline.ObservedHistoryAgeDays = int(age / (24 * time.Hour))
			baseline.HasSufficientHistory = age >= situations.SufficientHistoryAge
		}
		from := episode.StartedAt.Add(-situations.NoveltyWindow)
		var durations []time.Duration
		for _, earlier := range history {
			if earlier.AlertDefinitionID != episode.AlertDefinitionID || earlier.ID == episode.ID ||
				earlier.StartedAt.Before(from) || !earlier.StartedAt.Before(episode.StartedAt) {
				continue
			}
			baseline.Occurrences++
			// Only an episode whose windows were all resolved by the source has a measured duration.
			resolved := !slices.ContainsFunc(earlier.Edges.Instances, func(window *ent.AlertInstance) bool {
				return window.EndReason == nil || *window.EndReason != ali.EndReasonResolved
			})
			if earlier.ClosedAt != nil && resolved {
				durations = append(durations, newAlertEpisodeState(earlier.Edges.Instances).firingDuration(*earlier.ClosedAt))
			}
		}
		if len(durations) > 0 {
			slices.Sort(durations)
			middle := len(durations) / 2
			median := durations[middle]
			if len(durations)%2 == 0 {
				median = (durations[middle-1] + durations[middle]) / 2
			}
			baseline.MedianDurationSeconds = new(int64(median / time.Second))
		}
		baselines[episode.ID] = baseline
	}
	return baselines, nil
}
