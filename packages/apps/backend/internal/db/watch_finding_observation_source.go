package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
	wch "github.com/rezible/rezible/ent/watch"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	"github.com/rezible/rezible/pkg/watches"
)

// WatchFindingObservationSource describes the allowed findings of watches as situation observations,
// produced by their definitions' observation sources. A finding is about its watch's scope's entity alone, in its
// watch's environment. It presents its watch's current assessment, with the time the regression was first
// confirmed.
type WatchFindingObservationSource struct {
	db rez.Database
}

var _ rez.SituationObservationSource = (*WatchFindingObservationSource)(nil)

func NewWatchFindingObservationSource(db rez.Database) *WatchFindingObservationSource {
	return &WatchFindingObservationSource{db: db}
}

func (s *WatchFindingObservationSource) SituationObservationKind() schematypes.SituationObservationKind {
	return schematypes.SituationObservationKindWatchFinding
}

// LoadObservations describes the findings from their watches' assessments and stored results. Their envelopes
// summarize the results, so the results are loaded for envelopes too.
func (s *WatchFindingObservationSource) LoadObservations(ctx context.Context, refs []rez.SituationObservationRef, opts rez.LoadSituationObservationsOptions) ([]rez.SituationObservation, error) {
	ids := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		if ref.WatchFindingID != uuid.Nil {
			ids = append(ids, ref.WatchFindingID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	queryFindings := s.db.Client(ctx).WatchFinding.Query().
		Where(wfd.IDIn(ids...), wfd.NoticeEQ(wfd.NoticeAllowed)).
		WithWatch(func(query *ent.WatchQuery) {
			query.WithAutoWatchDefinition(func(query *ent.AutoWatchDefinitionQuery) {
				query.WithObservationSource()
			}).
				WithCheckResults(func(query *ent.WatchCheckResultQuery) {
					query.Order(wcr.ByBucketStart(), wcr.ByID())
				})
		})
	findings, queryErr := queryFindings.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query watch findings: %w", queryErr)
	}
	observations := make([]rez.SituationObservation, 0, len(findings))
	for _, finding := range findings {
		facts, lastActivityAt := s.facts(finding)
		observation := rez.SituationObservation{SituationObservationEnvelope: s.envelope(finding, facts)}
		if !opts.EnvelopeOnly {
			observation.LastActivityAt = lastActivityAt
			observation.Revision = finding.Edges.Watch.AssessmentRevision
			observation.WatchFinding = &facts
			if entityID := finding.Edges.Watch.KnowledgeEntityID; entityID != nil {
				observation.EntityIDs = []uuid.UUID{*entityID}
			}
		}
		observations = append(observations, observation)
	}
	return observations, nil
}

// facts describe the finding from its watch's assessment and results: the baseline hour's rate, and the peak and
// newest rates of its assessed evaluation results within the current evaluation and of its recovery results, with
// the end of the newest of those, and no earlier than the first confirmation. A finding's watch is a deployment's.
func (s *WatchFindingObservationSource) facts(finding *ent.WatchFinding) (schematypes.SituationWatchFindingFacts, time.Time) {
	watch := finding.Edges.Watch
	facts := schematypes.SituationWatchFindingFacts{
		WatchID:        watch.ID,
		ChangePointID:  *watch.ChangePointID,
		Status:         watch.Status,
		ConfirmedAt:    finding.ConfirmedAt,
		NoticesEnabled: s.watchSendsNotices(watch.Edges.AutoWatchDefinition),
	}
	judged := watches.JudgeErrorRatio(watch.Check.Thresholds(), watch.EvalEnd, watch.Edges.CheckResults)
	if rate := judged.Baseline.Rate(); judged.Baseline.Requests > 0 {
		facts.BaselineErrorRate = rate
	}
	lastActivityAt := finding.ConfirmedAt
	for i, result := range judged.Results {
		judgment := judged.Judgments[i]
		values := watches.ErrorRatioValues(result)
		if result.Phase == wcr.PhaseBaseline || !judgment.InWindow || !judgment.Status.Assessed() || values == nil || values.ErrorRate == nil {
			continue
		}
		facts.PeakErrorRate = max(facts.PeakErrorRate, *values.ErrorRate)
		facts.LatestErrorRate = *values.ErrorRate
		if result.BucketEnd.After(lastActivityAt) {
			lastActivityAt = result.BucketEnd
		}
	}
	return facts, lastActivityAt
}

// envelope presents the watch's current assessment. A regression is active while its recovery is watched, and
// finishes when it recovers or goes unverified. A correction of the watch's timing that no longer confirms it
// finishes it at its first confirmation.
func (s *WatchFindingObservationSource) envelope(finding *ent.WatchFinding, facts schematypes.SituationWatchFindingFacts) rez.SituationObservationEnvelope {
	watch := finding.Edges.Watch
	definition := watch.Edges.AutoWatchDefinition
	source := definition.Edges.ObservationSource
	entityID := watch.KnowledgeEntityID
	confirmationBuckets := watch.Check.Thresholds().ConfirmationBuckets
	envelope := rez.SituationObservationEnvelope{
		Ref:   rez.SituationObservationRef{WatchFindingID: finding.ID},
		Title: definition.Title + ": error rate rose after a deployment",
		Source: &rez.SituationObservationEnvelopeSource{
			ID:       source.ID,
			EntityID: entityID,
		},
		Attention:      source.AttentionLevel,
		AttentionSetAt: source.AttentionSetAt,
		Severity:       schematypes.SignalSeverityWarning,
		Active:         watch.Status == schematypes.WatchStatusRegression,
		StartedAt:      finding.ConfirmedAt.Add(-time.Duration(confirmationBuckets) * watches.BucketSize),
		FinishedAt:     watch.RegressionFinishedAt,
		EnvironmentID:  *watch.EnvironmentID,
	}
	if !watch.Status.Confirmed() {
		envelope.FinishedAt = &finding.ConfirmedAt
	}
	if entityID != nil {
		envelope.Link = &rez.SituationObservationLink{Kind: rez.SituationObservationLinkService, ID: *entityID}
	}
	rates := fmt.Sprintf("peaked at %.2f%% against a %.2f%% baseline", facts.PeakErrorRate*100, facts.BaselineErrorRate*100)
	switch watch.Status {
	case schematypes.WatchStatusRegression:
		envelope.Summary = fmt.Sprintf("Error rate %s; latest %.2f%%. Watching for recovery.", rates, facts.LatestErrorRate*100)
	case schematypes.WatchStatusRecovered:
		envelope.Summary = fmt.Sprintf("Recovered: error rate %s, then stayed within recovery tolerance.", rates)
	case schematypes.WatchStatusRecoveryUnverified:
		envelope.Summary = fmt.Sprintf("Recovery unverified: error rate %s and was not seen to recover before the watch ended.", rates)
	default:
		envelope.Summary = "No longer confirmed: the deployment's corrected timing places the confirming buckets outside its evaluation."
	}
	return envelope
}

// watchSendsNotices reports whether the definition is active with notices enabled.
func (s *WatchFindingObservationSource) watchSendsNotices(definition *ent.AutoWatchDefinition) bool {
	return definition.Mode == awd.ModeNoticesEnabled && definition.DisabledAt == nil
}

// lockFindingWatches takes a shared lock on the definitions of the findings' watches, held to the end of the
// caller's transaction. Disabling a definition or switching it back to shadow locks its row for update, so an
// evaluation that holds the lock raises by the definition's state as it commits.
func (s *WatchFindingObservationSource) lockFindingWatches(ctx context.Context, client *ent.Client, findingIDs []uuid.UUID) error {
	if len(findingIDs) == 0 {
		return nil
	}
	queryDefinitionIDs := client.Watch.Query().
		Where(wch.HasFindingWith(wfd.IDIn(findingIDs...)), wch.AutoWatchDefinitionIDNotNil()).
		Select(wch.FieldAutoWatchDefinitionID)
	findingWatches, queryErr := queryDefinitionIDs.All(ctx)
	if queryErr != nil {
		return fmt.Errorf("query watch finding definitions: %w", queryErr)
	}
	ids := make([]uuid.UUID, 0, len(findingWatches))
	for _, watch := range findingWatches {
		ids = append(ids, *watch.AutoWatchDefinitionID)
	}
	lockDefinitions := client.AutoWatchDefinition.Query().
		Where(awd.IDIn(ids...)).
		Order(awd.ByID()).
		ForShare()
	if _, lockErr := lockDefinitions.IDs(ctx); lockErr != nil {
		return fmt.Errorf("lock watch finding definitions: %w", lockErr)
	}
	return nil
}

// LockSourceObservations locks the definition that owns the source, which a watch's check takes before deciding
// its finding or changing its assessment, and returns its allowed findings whose regression is still watched.
// Without the lock, a finding decided while the source changes could be evaluated with the source's old state and
// never be told of the change.
func (s *WatchFindingObservationSource) LockSourceObservations(ctx context.Context, sourceID uuid.UUID) ([]rez.SituationObservationRef, error) {
	client := s.db.Client(ctx)
	lockDefinition := client.AutoWatchDefinition.Query().
		Where(awd.HasObservationSourceWith(obsrc.ID(sourceID))).
		ForUpdate()
	definition, lockErr := lockDefinition.Only(ctx)
	if lockErr != nil {
		return nil, fmt.Errorf("lock auto watch definition: %w", lockErr)
	}
	queryFindings := client.WatchFinding.Query().
		Where(
			wfd.NoticeEQ(wfd.NoticeAllowed),
			wfd.HasWatchWith(wch.AutoWatchDefinitionID(definition.ID), wch.StatusEQ(schematypes.WatchStatusRegression)),
		)
	findingIDs, queryErr := queryFindings.IDs(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query active watch findings: %w", queryErr)
	}
	refs := make([]rez.SituationObservationRef, len(findingIDs))
	for i, id := range findingIDs {
		refs[i] = rez.SituationObservationRef{WatchFindingID: id}
	}
	return refs, nil
}
