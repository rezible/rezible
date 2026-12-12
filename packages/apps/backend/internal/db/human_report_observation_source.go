package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	hr "github.com/rezible/rezible/ent/humanreport"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

// humanReportRevision is the revision of every report, which never changes. It is above the unset observed
// revision, so an investigation sees a report once, including after a merge moves it into another situation.
const humanReportRevision = 1

// HumanReportObservationSource describes people's reports as situation observations. A report has no observation
// source, is about the service its reporter picked, if any, and is never active: it holds its situation open
// without holding correlation open past the activity window. It finishes when the situation observing it closes.
type HumanReportObservationSource struct {
	db rez.Database
}

var _ rez.SituationObservationSource = (*HumanReportObservationSource)(nil)

func NewHumanReportObservationSource(db rez.Database) *HumanReportObservationSource {
	return &HumanReportObservationSource{db: db}
}

func (s *HumanReportObservationSource) SituationObservationKind() schematypes.SituationObservationKind {
	return schematypes.SituationObservationKindHumanReport
}

func (s *HumanReportObservationSource) LoadObservations(ctx context.Context, refs []rez.SituationObservationRef, opts rez.LoadSituationObservationsOptions) ([]rez.SituationObservation, error) {
	ids := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		if ref.HumanReportID != uuid.Nil {
			ids = append(ids, ref.HumanReportID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	queryReports := s.db.Client(ctx).HumanReport.Query().
		Where(hr.IDIn(ids...)).
		WithSituationObservations(func(query *ent.SituationObservationQuery) {
			query.WithSituation()
		})
	reports, queryErr := queryReports.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query human reports: %w", queryErr)
	}
	observations := make([]rez.SituationObservation, 0, len(reports))
	for _, report := range reports {
		observation := rez.SituationObservation{SituationObservationEnvelope: s.envelope(report)}
		if !opts.EnvelopeOnly {
			observation.LastActivityAt = report.ReportedAt
			observation.Revision = humanReportRevision
			if report.ServiceEntityID != nil {
				observation.EntityIDs = []uuid.UUID{*report.ServiceEntityID}
			}
		}
		observations = append(observations, observation)
	}
	return observations, nil
}

func (s *HumanReportObservationSource) envelope(report *ent.HumanReport) rez.SituationObservationEnvelope {
	envelope := rez.SituationObservationEnvelope{
		Ref:           rez.SituationObservationRef{HumanReportID: report.ID},
		Title:         report.Title,
		Attention:     obsrc.DefaultAttentionLevel,
		Severity:      schematypes.SignalSeverityUnknown,
		StartedAt:     report.ReportedAt,
		EnvironmentID: report.EnvironmentID,
		Summary:       "Reported by a person.",
	}
	if firstLine, _, _ := strings.Cut(strings.TrimSpace(report.Description), "\n"); firstLine != "" {
		envelope.Summary = firstLine
	}
	// A report belongs to one situation, which a merge replaces with its target.
	for _, observation := range report.Edges.SituationObservations {
		if situation := observation.Edges.Situation; situation != nil {
			envelope.FinishedAt = situation.ClosedAt
		}
	}
	return envelope
}

// LockSourceObservations is never called for reports: they have no observation source.
func (s *HumanReportObservationSource) LockSourceObservations(ctx context.Context, sourceID uuid.UUID) ([]rez.SituationObservationRef, error) {
	return nil, fmt.Errorf("human reports have no observation source")
}
