package db

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ald "github.com/rezible/rezible/ent/alertdefinition"
	ale "github.com/rezible/rezible/ent/alertepisode"
	ali "github.com/rezible/rezible/ent/alertinstance"
	nev "github.com/rezible/rezible/ent/normalizedevent"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/alerts"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
)

// AlertEpisodeObservationSource describes alert episodes as situation observations, produced by their
// definitions' observation sources.
type AlertEpisodeObservationSource struct {
	db    rez.Database
	clock rez.Clock
}

var _ rez.SituationObservationMetricSource = (*AlertEpisodeObservationSource)(nil)

func NewAlertEpisodeObservationSource(db rez.Database, clock rez.Clock) *AlertEpisodeObservationSource {
	return &AlertEpisodeObservationSource{db: db, clock: clock}
}

func (s *AlertEpisodeObservationSource) SituationObservationKind() schematypes.SituationObservationKind {
	return schematypes.SituationObservationKindAlertEpisode
}

// episodeIDs are the alert episode IDs of the references.
func (s *AlertEpisodeObservationSource) episodeIDs(refs []rez.SituationObservationRef) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		if ref.AlertEpisodeID != uuid.Nil {
			ids = append(ids, ref.AlertEpisodeID)
		}
	}
	return ids
}

// LoadObservations describes the observed alert episodes from their stored state: their definitions and
// windows, with the windows' events unless only envelopes are asked for, and their definitions' baselines
// when asked for history.
func (s *AlertEpisodeObservationSource) LoadObservations(ctx context.Context, refs []rez.SituationObservationRef, opts rez.LoadSituationObservationsOptions) ([]rez.SituationObservation, error) {
	alertEpisodeIDs := s.episodeIDs(refs)
	if len(alertEpisodeIDs) == 0 {
		return nil, nil
	}
	queryEpisodes := s.db.Client(ctx).AlertEpisode.Query().
		Where(ale.IDIn(alertEpisodeIDs...)).
		WithAlertDefinition(func(query *ent.AlertDefinitionQuery) {
			query.WithObservationSource()
		}).
		WithInstances(func(query *ent.AlertInstanceQuery) {
			if opts.EnvelopeOnly {
				return
			}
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
	if opts.History && !opts.EnvelopeOnly {
		loaded, baselinesErr := s.baselines(ctx, episodes)
		if baselinesErr != nil {
			return nil, baselinesErr
		}
		baselines = loaded
	}

	asOf := s.clock.Now()
	observations := make([]rez.SituationObservation, 0, len(episodes))
	for _, episode := range episodes {
		windows := alerts.NewEpisodeWindows(episode.Edges.Instances)
		observation := rez.SituationObservation{SituationObservationEnvelope: s.envelope(episode, windows)}
		if !opts.EnvelopeOnly {
			s.addEvidence(&observation, episode, windows, baselines[episode.ID], asOf)
		}
		observations = append(observations, observation)
	}
	return observations, nil
}

// envelope describes the episode from its definition, its source and its windows, oldest fired first.
func (s *AlertEpisodeObservationSource) envelope(episode *ent.AlertEpisode, windows alerts.EpisodeWindows) rez.SituationObservationEnvelope {
	definition := episode.Edges.AlertDefinition
	source := definition.Edges.ObservationSource
	envelope := rez.SituationObservationEnvelope{
		Ref:   rez.SituationObservationRef{AlertEpisodeID: episode.ID},
		Title: definition.Title,
		Source: &rez.SituationObservationEnvelopeSource{
			ID:       source.ID,
			EntityID: definition.KnowledgeEntityID,
		},
		Attention:            source.AttentionLevel,
		AttentionSetAt:       source.AttentionSetAt,
		Severity:             episode.HighestSeverity,
		StartedAt:            episode.StartedAt,
		FinishedAt:           episode.ClosedAt,
		EnvironmentID:        episode.EnvironmentID,
		EnvironmentSegmentID: episode.EnvironmentSegmentID,
		Link: &rez.SituationObservationLink{
			Kind: rez.SituationObservationLinkAlertDefinition,
			ID:   definition.ID,
		},
		HasMetric: true,
	}
	for _, window := range windows {
		envelope.Active = envelope.Active || window.EndedAt == nil
	}
	if len(windows) > 0 {
		envelope.Summary = windows[len(windows)-1].Summary
	}
	return envelope
}

// addEvidence adds the episode's windows' events, its facts as of asOf and its baseline to its observation.
func (s *AlertEpisodeObservationSource) addEvidence(observation *rez.SituationObservation, episode *ent.AlertEpisode, windows alerts.EpisodeWindows, baseline schematypes.SituationBaselineFacts, asOf time.Time) {
	definition := episode.Edges.AlertDefinition
	facts := windows.Facts(asOf)
	facts.Severity = episode.HighestSeverity
	facts.Description = definition.Description
	facts.Definition = definition.Definition
	facts.IdentityGroupLabels = episode.IdentityGroupLabels
	facts.Baseline = baseline

	for _, window := range windows {
		for _, link := range window.Edges.Events {
			observation.EventIDs = append(observation.EventIDs, link.EventID)
			if receivedAt := link.Edges.Event.ReceivedAt; receivedAt.After(observation.LastActivityAt) {
				observation.LastActivityAt = receivedAt
			}
		}
	}
	slices.SortFunc(observation.EventIDs, func(a, b uuid.UUID) int {
		return bytes.Compare(a[:], b[:])
	})
	observation.Active = facts.Active
	observation.Revision = len(observation.EventIDs)
	observation.Alert = &facts
}

// LockSourceObservations locks the definition that owns the source, which every write to the definition's
// episodes takes first, and returns its unclosed episodes. Without the lock, an episode created while the
// source changes could be evaluated with the source's old state and never be told of the change.
func (s *AlertEpisodeObservationSource) LockSourceObservations(ctx context.Context, sourceID uuid.UUID) ([]rez.SituationObservationRef, error) {
	client := s.db.Client(ctx)
	lockDefinition := client.AlertDefinition.Query().
		Where(ald.HasObservationSourceWith(obsrc.ID(sourceID))).
		ForUpdate()
	definition, lockErr := lockDefinition.Only(ctx)
	if lockErr != nil {
		return nil, fmt.Errorf("lock alert definition: %w", lockErr)
	}
	queryEpisodes := client.AlertEpisode.Query().
		Where(ale.AlertDefinitionID(definition.ID), ale.ClosedAtIsNil())
	episodeIDs, queryErr := queryEpisodes.IDs(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query unclosed alert episodes: %w", queryErr)
	}
	refs := make([]rez.SituationObservationRef, len(episodeIDs))
	for i, id := range episodeIDs {
		refs[i] = rez.SituationObservationRef{AlertEpisodeID: id}
	}
	return refs, nil
}

// ReadObservationMetric reads the episode's definition and windows, and the expression its newest notification
// stated.
func (s *AlertEpisodeObservationSource) ReadObservationMetric(ctx context.Context, ref rez.SituationObservationRef) (*rez.ObservationMetric, error) {
	if ref.AlertEpisodeID == uuid.Nil {
		return nil, fmt.Errorf("%w: not an alert episode observation", errs.ErrInvalidInput)
	}
	client := s.db.Client(ctx)
	queryEpisode := client.AlertEpisode.Query().
		Where(ale.ID(ref.AlertEpisodeID)).
		WithAlertDefinition().
		WithInstances(func(query *ent.AlertInstanceQuery) {
			query.WithEvents()
		})
	episode, episodeErr := queryEpisode.Only(ctx)
	if episodeErr != nil {
		return nil, fmt.Errorf("query alert episode: %w", episodeErr)
	}
	metric := &rez.ObservationMetric{
		SourceName: episode.Edges.AlertDefinition.Title,
		StartedAt:  episode.StartedAt,
		FinishedAt: episode.ClosedAt,
	}
	var eventIDs []uuid.UUID
	for _, window := range episode.Edges.Instances {
		if window.EndedAt == nil {
			metric.ActiveLabels = append(metric.ActiveLabels, window.Labels)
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

// alertBaselines describes, for each episode, how often its definition fired in its environment within the
// novelty window before it started and for how long, from the stored episodes. The environment's earliest
// episode dates how long its alert history is.
func (s *AlertEpisodeObservationSource) baselines(ctx context.Context, episodes []*ent.AlertEpisode) (map[uuid.UUID]schematypes.SituationBaselineFacts, error) {
	baselines := make(map[uuid.UUID]schematypes.SituationBaselineFacts, len(episodes))
	if len(episodes) == 0 {
		return baselines, nil
	}
	client := s.db.Client(ctx)
	earliest := make(map[uuid.UUID]time.Time)
	for _, episode := range episodes {
		if _, loaded := earliest[episode.EnvironmentID]; loaded {
			continue
		}
		queryEarliest := client.AlertEpisode.Query().
			Where(ale.EnvironmentID(episode.EnvironmentID)).
			Order(ale.ByStartedAt()).
			Select(ale.FieldStartedAt)
		first, earliestErr := queryEarliest.First(ctx)
		if earliestErr != nil {
			return nil, fmt.Errorf("query earliest alert episode: %w", earliestErr)
		}
		earliest[episode.EnvironmentID] = first.StartedAt
	}

	windows := make([]predicate.AlertEpisode, len(episodes))
	for i, episode := range episodes {
		windows[i] = ale.And(
			ale.AlertDefinitionID(episode.AlertDefinitionID),
			ale.EnvironmentID(episode.EnvironmentID),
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
		if age := episode.StartedAt.Sub(earliest[episode.EnvironmentID]); age > 0 {
			baseline.ObservedHistoryAgeDays = int(age / (24 * time.Hour))
			baseline.HasSufficientHistory = age >= situations.SufficientHistoryAge
		}
		from := episode.StartedAt.Add(-situations.NoveltyWindow)
		var durations []time.Duration
		for _, earlier := range history {
			if earlier.AlertDefinitionID != episode.AlertDefinitionID || earlier.EnvironmentID != episode.EnvironmentID || earlier.ID == episode.ID ||
				earlier.StartedAt.Before(from) || !earlier.StartedAt.Before(episode.StartedAt) {
				continue
			}
			baseline.Occurrences++
			// Only an episode whose windows were all resolved by the source has a measured duration.
			resolved := !slices.ContainsFunc(earlier.Edges.Instances, func(window *ent.AlertInstance) bool {
				return window.EndReason == nil || *window.EndReason != ali.EndReasonResolved
			})
			if earlier.ClosedAt != nil && resolved {
				durations = append(durations, alerts.NewEpisodeWindows(earlier.Edges.Instances).FiringDuration(*earlier.ClosedAt))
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
