package db

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	ic "github.com/rezible/rezible/ent/incidentchange"
	ol "github.com/rezible/rezible/ent/operationallearning"
	"github.com/rezible/rezible/ent/retrospective"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sit "github.com/rezible/rezible/ent/situation"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
)

// maxDraftChangedFiles is how many changed files of a shipped pull request a draft names.
const maxDraftChangedFiles = 3

var errRetrospectiveClosed = errs.New(errs.CodeConflict, "This retrospective is closed.")

// RetrospectiveDraftService composes a retrospective's draft from its incident's evidence when it is read, and
// confirms the takeaways it lists. It is separate from RetrospectiveService because situation summaries depend,
// through the Slack integration, on incident management, which depends on RetrospectiveService.
type RetrospectiveDraftService struct {
	db         rez.Database
	clock      rez.Clock
	incidents  rez.IncidentDetailsService
	situations rez.SituationBriefService
	outcomes   rez.OutcomeVerificationService
	learnings  rez.OperationalLearningService
}

func NewRetrospectiveDraftService(db rez.Database, clock rez.Clock, incidents rez.IncidentDetailsService, situations rez.SituationBriefService, outcomes rez.OutcomeVerificationService, learnings rez.OperationalLearningService) *RetrospectiveDraftService {
	return &RetrospectiveDraftService{
		db:         db,
		clock:      clock,
		incidents:  incidents,
		situations: situations,
		outcomes:   outcomes,
		learnings:  learnings,
	}
}

func (s *RetrospectiveDraftService) GetRetrospectiveDraft(ctx context.Context, retrospectiveID uuid.UUID) (*rez.RetrospectiveDraft, error) {
	retro, getErr := s.db.Client(ctx).Retrospective.Get(ctx, retrospectiveID)
	if getErr != nil {
		return nil, fmt.Errorf("get retrospective: %w", getErr)
	}
	evidence, evidenceErr := s.loadEvidence(ctx, retro.IncidentID)
	if evidenceErr != nil {
		return nil, evidenceErr
	}
	blocks := evidence.blocks()
	var takeawayIDs []uuid.UUID
	for _, block := range blocks {
		if block.Kind == rez.RetrospectiveDraftTakeaway && block.LearningID != nil {
			takeawayIDs = append(takeawayIDs, *block.LearningID)
		}
	}
	queryConfirmed := s.db.Client(ctx).OperationalLearning.Query().
		Where(ol.IDIn(takeawayIDs...), ol.ConfirmedAtNotNil()).
		WithConfirmedBy().
		Order(ol.ByConfirmedAt(), ol.ByID())
	confirmed, confirmedErr := queryConfirmed.All(ctx)
	if confirmedErr != nil {
		return nil, fmt.Errorf("query confirmed takeaways: %w", confirmedErr)
	}
	draft := &rez.RetrospectiveDraft{
		Retrospective:      retro,
		Blocks:             blocks,
		BuiltAt:            s.clock.Now(),
		ConfirmedTakeaways: confirmed,
	}
	return draft, nil
}

// loadEvidence reads what the draft is written from: the incident with its milestones, the summary and
// outcomes of each linked situation, newest first, and the incident's actions and change links.
func (s *RetrospectiveDraftService) loadEvidence(ctx context.Context, incidentID uuid.UUID) (*retrospectiveDraftEvidence, error) {
	inc, incidentErr := s.incidents.GetIncident(ctx, incident.ID(incidentID))
	if incidentErr != nil {
		return nil, fmt.Errorf("get incident: %w", incidentErr)
	}
	evidence := &retrospectiveDraftEvidence{incident: inc}
	linked := slices.Clone(inc.Edges.Situations)
	slices.SortFunc(linked, func(a, b *ent.Situation) int {
		if byOpened := b.OpenedAt.Compare(a.OpenedAt); byOpened != 0 {
			return byOpened
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	for _, situation := range linked {
		summary, summaryErr := s.situations.GetSituationSummary(ctx, situation.ID)
		if summaryErr != nil {
			return nil, fmt.Errorf("get situation summary: %w", summaryErr)
		}
		outcomes, outcomesErr := s.outcomes.ListSituationOutcomes(ctx, situation.ID)
		if outcomesErr != nil {
			return nil, fmt.Errorf("list situation outcomes: %w", outcomesErr)
		}
		evidence.situations = append(evidence.situations, retrospectiveDraftSituation{summary: summary, outcomes: outcomes})
	}
	actions, actionsErr := s.incidents.ListIncidentActions(ctx, incidentID)
	if actionsErr != nil {
		return nil, fmt.Errorf("list incident actions: %w", actionsErr)
	}
	evidence.actions = actions
	changes, changesErr := s.incidents.ListIncidentChanges(ctx, incidentID)
	if changesErr != nil {
		return nil, fmt.Errorf("list incident changes: %w", changesErr)
	}
	evidence.changes = changes
	return evidence, nil
}

// ConfirmRetrospectiveTakeaway confirms, as the context's user, the learning a takeaway of the retrospective's
// draft states, when its text is the takeaway's text as the person saw it. A confirmed learning is returned as it
// is.
func (s *RetrospectiveDraftService) ConfirmRetrospectiveTakeaway(ctx context.Context, retrospectiveID uuid.UUID, params rez.ConfirmRetrospectiveTakeawayParams) (*ent.OperationalLearning, error) {
	if _, userOK := execution.GetContext(ctx).UserID(); !userOK {
		return nil, errs.ErrForbidden
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.OperationalLearning, error) {
		// The row lock orders the confirmation with closing, after which takeaways are no longer confirmed here.
		lockRetrospective := tx.Retrospective.Query().
			Where(retrospective.ID(retrospectiveID)).
			ForUpdate()
		retro, lockErr := lockRetrospective.Only(ctx)
		if lockErr != nil {
			return nil, fmt.Errorf("lock retrospective: %w", lockErr)
		}
		if retro.State == retrospective.StateClosed {
			return nil, errRetrospectiveClosed
		}
		listed, listedErr := s.listsTakeaway(ctx, tx, retro.IncidentID, params)
		if listedErr != nil {
			return nil, listedErr
		}
		if !listed {
			return nil, errs.New(errs.CodeConflict, "This takeaway is no longer in the draft. Reload it and try again.")
		}
		current, getErr := tx.OperationalLearning.Get(ctx, params.LearningID)
		if getErr != nil {
			return nil, fmt.Errorf("get operational learning: %w", getErr)
		}
		if current.ConfirmedAt != nil {
			return current, nil
		}
		learning, confirmErr := s.learnings.ConfirmOperationalLearning(ctx, params.LearningID)
		if confirmErr != nil {
			return nil, confirmErr
		}
		if learning.Body != params.Body {
			return nil, errs.New(errs.CodeConflict, "This learning says something else now. Reload the draft and try again.")
		}
		return learning, nil
	})
}

// listsTakeaway reports whether the incident's draft lists the takeaway with the text the person saw: an
// extracted learning among those its linked situations' summaries list, as they stand.
func (s *RetrospectiveDraftService) listsTakeaway(ctx context.Context, tx *ent.Client, incidentID uuid.UUID, params rez.ConfirmRetrospectiveTakeawayParams) (bool, error) {
	querySituations := tx.Situation.Query().
		Where(sit.HasIncidentsWith(incident.ID(incidentID)))
	situationIDs, situationsErr := querySituations.IDs(ctx)
	if situationsErr != nil {
		return false, fmt.Errorf("query incident situations: %w", situationsErr)
	}
	for _, situationID := range situationIDs {
		// These are the learnings GetSituationSummary lists for the situation.
		listParams := rez.ListOperationalLearningsParams{
			ListParams:  ent.ListParams{PageSize: rezai.MaxRecalledLearnings},
			SituationID: &situationID,
			Statuses:    []ol.Status{ol.StatusActive},
		}
		learnings, listErr := s.learnings.ListOperationalLearnings(ctx, listParams)
		if listErr != nil {
			return false, fmt.Errorf("list situation learnings: %w", listErr)
		}
		for _, learning := range learnings.Data {
			if learning.ID == params.LearningID {
				return learning.Origin != ol.OriginHuman && learning.Body == params.Body, nil
			}
		}
	}
	return false, nil
}

// retrospectiveDraftEvidence is what an incident's retrospective draft is written from.
type retrospectiveDraftEvidence struct {
	// incident has its milestones loaded.
	incident *ent.Incident
	// situations are the linked situations, newest first.
	situations []retrospectiveDraftSituation
	// actions are the incident's actions and its linked situations', as ListIncidentActions lists them.
	actions []*ent.SystemAnalysisEntry
	// changes are the incident's change links, as ListIncidentChanges lists them.
	changes []*ent.IncidentChange
}

type retrospectiveDraftSituation struct {
	summary  *rez.SituationSummary
	outcomes *rez.SituationOutcomes
}

// blocks writes the draft: the timeline, what the linked situations' investigations found, the linked changes,
// the actions taken, the outcomes, then the extracted learnings as takeaways. Each block cites what it states.
func (e retrospectiveDraftEvidence) blocks() []rez.RetrospectiveDraftBlock {
	blocks := []rez.RetrospectiveDraftBlock{}
	if timeline := e.timeline(); timeline != nil {
		blocks = append(blocks, *timeline)
	}
	blocks = append(blocks, e.situationBlocks()...)
	if changes := e.changeBlock(); changes != nil {
		blocks = append(blocks, *changes)
	}
	if actions := e.actionBlock(); actions != nil {
		blocks = append(blocks, *actions)
	}
	if outcomes := e.outcomeBlock(); outcomes != nil {
		blocks = append(blocks, *outcomes)
	}
	return append(blocks, e.takeaways()...)
}

func (e retrospectiveDraftEvidence) timeline() *rez.RetrospectiveDraftBlock {
	milestones := e.incident.Edges.Milestones
	if len(milestones) == 0 {
		return nil
	}
	block := e.block(rez.RetrospectiveDraftTimeline, "summary", "Timeline")
	for _, milestone := range milestones {
		line := e.time(milestone.Timestamp) + " " + e.label(string(milestone.Kind))
		if description := strings.TrimSpace(milestone.Description); description != "" {
			line += ": " + description
		}
		block.Lines = append(block.Lines, line)
		block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesMilestone, milestone.ID))
	}
	return &block
}

func (e retrospectiveDraftEvidence) situationBlocks() []rez.RetrospectiveDraftBlock {
	var blocks []rez.RetrospectiveDraftBlock
	for _, linked := range e.situations {
		situation := linked.summary.Situation
		block := e.block(rez.RetrospectiveDraftSituation, "background", situation.Reference()+" "+situation.Title)
		block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesSituation, situation.ID))
		for _, finding := range linked.summary.Findings {
			block.Lines = append(block.Lines, finding.Title+": "+finding.Body)
			block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesFindingVersion, finding.ID))
		}
		if len(block.Lines) == 0 {
			block.Lines = append(block.Lines, "Its investigation recorded no findings.")
		}
		blocks = append(blocks, block)
	}
	return blocks
}

func (e retrospectiveDraftEvidence) changeBlock() *rez.RetrospectiveDraftBlock {
	block := e.block(rez.RetrospectiveDraftChanges, "background", "Changes")
	for _, change := range e.changes {
		line := e.changeRole(change) + ": " + e.changeLabel(change)
		if note := strings.TrimSpace(change.Note); note != "" {
			line += " (" + note + ")"
		}
		block.Lines = append(block.Lines, line)
		if change.ChangeProposalID != nil {
			block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesChangeProposal, *change.ChangeProposalID))
		} else if change.ChangePointID != nil {
			block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesChangePoint, *change.ChangePointID))
		}
	}
	seen := mapset.NewThreadUnsafeSet[uuid.UUID]()
	for _, linked := range e.situations {
		for _, revision := range linked.summary.Proposals {
			proposal := revision.Edges.ChangeProposal
			if proposal == nil || !seen.Add(revision.ID) {
				continue
			}
			block.Lines = append(block.Lines, fmt.Sprintf("Shipped #%d %q, changing %s", proposal.Number, proposal.Title, e.changedFiles(revision.ChangedFilesSummary)))
			block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesProposalRevision, revision.ID))
		}
	}
	if len(block.Lines) == 0 {
		return nil
	}
	return &block
}

func (e retrospectiveDraftEvidence) actionBlock() *rez.RetrospectiveDraftBlock {
	if len(e.actions) == 0 {
		return nil
	}
	block := e.block(rez.RetrospectiveDraftActions, "summary", "Actions taken")
	for _, action := range e.actions {
		line := action.Title
		if action.OccurredAt != nil {
			line = e.time(*action.OccurredAt) + " " + line
		}
		block.Lines = append(block.Lines, line)
		block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesAnalysisEntry, action.ID))
	}
	return &block
}

func (e retrospectiveDraftEvidence) outcomeBlock() *rez.RetrospectiveDraftBlock {
	block := e.block(rez.RetrospectiveDraftOutcomes, "summary", "Recovery")
	for _, linked := range e.situations {
		for _, verification := range linked.outcomes.Verifications {
			line := fmt.Sprintf("%s: recovery %s", linked.summary.Situation.Reference(), e.label(string(verification.RecoveryVerdict)))
			if summary := strings.TrimSpace(verification.Summary); summary != "" {
				line += ". " + summary
			}
			block.Lines = append(block.Lines, line)
			block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesOutcomeVerification, verification.ID))
		}
	}
	if len(block.Lines) == 0 {
		return nil
	}
	return &block
}

// takeaways are the learnings extracted from the linked situations, each once. People confirm them.
func (e retrospectiveDraftEvidence) takeaways() []rez.RetrospectiveDraftBlock {
	var blocks []rez.RetrospectiveDraftBlock
	seen := mapset.NewThreadUnsafeSet[uuid.UUID]()
	for _, linked := range e.situations {
		for _, learning := range linked.summary.Learnings {
			if learning.Origin == ol.OriginHuman || !seen.Add(learning.ID) {
				continue
			}
			block := e.block(rez.RetrospectiveDraftTakeaway, "lessons", e.label(string(learning.Kind)))
			block.Lines = []string{learning.Body}
			block.LearningID = &learning.ID
			block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesOperationalLearning, learning.ID))
			blocks = append(blocks, block)
		}
	}
	return blocks
}

func (e retrospectiveDraftEvidence) block(kind rez.RetrospectiveDraftBlockKind, section, title string) rez.RetrospectiveDraftBlock {
	block := rez.RetrospectiveDraftBlock{
		Kind:      kind,
		Section:   section,
		Title:     title,
		Lines:     []string{},
		Citations: []rez.RetrospectiveDraftCitation{},
	}
	return block
}

func (e retrospectiveDraftEvidence) cite(kind rez.RetrospectiveDraftCitationKind, id uuid.UUID) rez.RetrospectiveDraftCitation {
	return rez.RetrospectiveDraftCitation{Kind: kind, ID: id}
}

// time writes a time in UTC, to the minute, so the draft reads the same wherever it is built.
func (e retrospectiveDraftEvidence) time(at time.Time) string {
	return at.UTC().Format("2006-01-02 15:04 UTC")
}

// label writes an enum value for people: "unchanged_or_worse" as "Unchanged or worse".
func (e retrospectiveDraftEvidence) label(value string) string {
	words := strings.ReplaceAll(value, "_", " ")
	if words == "" {
		return words
	}
	return strings.ToUpper(words[:1]) + words[1:]
}

func (e retrospectiveDraftEvidence) changeRole(change *ent.IncidentChange) string {
	if change.Role != ic.RoleFix {
		return e.label(string(change.Role))
	}
	if change.ChangeProposalID != nil {
		return "Planned fix"
	}
	return "Applied fix"
}

// changeLabel names the linked change for people: a proposal by number and title, a runtime change by its
// subjects and version.
func (e retrospectiveDraftEvidence) changeLabel(change *ent.IncidentChange) string {
	if proposal := change.Edges.ChangeProposal; proposal != nil {
		return fmt.Sprintf("#%d %q", proposal.Number, proposal.Title)
	}
	point := change.Edges.ChangePoint
	if point == nil {
		return "the linked change"
	}
	names := mapset.NewThreadUnsafeSet[string]()
	for _, involvement := range point.Edges.Involvement {
		alias := involvement.Edges.SubjectAlias
		if alias != nil && alias.Edges.Entity != nil && alias.Edges.Entity.State.DisplayName != "" {
			names.Add(alias.Edges.Entity.State.DisplayName)
		}
	}
	sorted := names.ToSlice()
	slices.Sort(sorted)
	label := point.Kind
	if len(sorted) > 0 {
		label += " of " + strings.Join(sorted, ", ")
	}
	if details := point.Edges.DeploymentDetails; details != nil {
		if details.VersionLabel != nil && *details.VersionLabel != "" {
			label += " " + *details.VersionLabel
		} else if details.RevisionSha != nil && len(*details.RevisionSha) >= 7 {
			label += " " + (*details.RevisionSha)[:7]
		}
	}
	return label
}

func (e retrospectiveDraftEvidence) changedFiles(summary schematypes.ChangedFilesSummary) string {
	var paths []string
	for index, file := range summary.Files {
		if index == maxDraftChangedFiles {
			break
		}
		paths = append(paths, file.Path)
	}
	if len(paths) == 0 {
		return "no listed files"
	}
	listed := strings.Join(paths, ", ")
	total := max(summary.TotalFiles, len(summary.Files))
	if more := total - len(paths); more > 0 {
		listed += fmt.Sprintf(" and %d more", more)
	}
	return listed
}
