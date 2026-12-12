package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ic "github.com/rezible/rezible/ent/incidentchange"
	ol "github.com/rezible/rezible/ent/operationallearning"
	"github.com/rezible/rezible/ent/retrospective"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
)

// maxDraftChangedFiles is how many changed files of a shipped pull request a draft names.
const maxDraftChangedFiles = 3

var errRetrospectiveClosed = errs.New(errs.CodeConflict, "This retrospective is closed.")

// RetrospectiveDraftService composes a retrospective's draft from its incident's brief when it is read, and
// confirms the takeaways it lists. It is separate from RetrospectiveService because the incident brief depends,
// through the Slack integration, on incident management, which depends on RetrospectiveService.
type RetrospectiveDraftService struct {
	db        rez.Database
	clock     rez.Clock
	briefs    rez.IncidentBriefService
	learnings rez.OperationalLearningService
}

func NewRetrospectiveDraftService(db rez.Database, clock rez.Clock, briefs rez.IncidentBriefService, learnings rez.OperationalLearningService) (*RetrospectiveDraftService, error) {
	service := &RetrospectiveDraftService{
		db:        db,
		clock:     clock,
		briefs:    briefs,
		learnings: learnings,
	}
	return service, nil
}

func (s *RetrospectiveDraftService) GetRetrospectiveDraft(ctx context.Context, retrospectiveID uuid.UUID) (*rez.RetrospectiveDraft, error) {
	retro, getErr := s.db.Client(ctx).Retrospective.Get(ctx, retrospectiveID)
	if getErr != nil {
		return nil, fmt.Errorf("get retrospective: %w", getErr)
	}
	brief, briefErr := s.briefs.GetIncidentBrief(ctx, retro.IncidentID)
	if briefErr != nil {
		return nil, fmt.Errorf("get incident brief: %w", briefErr)
	}
	blocks := retrospectiveDraftEvidence{brief: brief}.blocks()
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
		// The draft is composed from the incident's brief as it stands.
		brief, briefErr := s.briefs.GetIncidentBrief(ctx, retro.IncidentID)
		if briefErr != nil {
			return nil, fmt.Errorf("get incident brief: %w", briefErr)
		}
		if !s.listsTakeaway(retrospectiveDraftEvidence{brief: brief}.blocks(), params) {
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

// listsTakeaway reports whether the draft's blocks list the takeaway with the text the person saw.
func (s *RetrospectiveDraftService) listsTakeaway(blocks []rez.RetrospectiveDraftBlock, params rez.ConfirmRetrospectiveTakeawayParams) bool {
	for _, block := range blocks {
		if block.Kind != rez.RetrospectiveDraftTakeaway || block.LearningID == nil {
			continue
		}
		if *block.LearningID == params.LearningID && len(block.Lines) == 1 && block.Lines[0] == params.Body {
			return true
		}
	}
	return false
}

// retrospectiveDraftEvidence is an incident's brief, which holds the evidence its retrospective's draft is
// written from.
type retrospectiveDraftEvidence struct {
	brief *rez.IncidentBrief
}

// blocks writes the draft: the timeline, what the linked situations' investigations found, the linked changes,
// the actions taken, the outcomes, then the extracted learnings as takeaways. Each block cites what it states.
func (e retrospectiveDraftEvidence) blocks() []rez.RetrospectiveDraftBlock {
	blocks := []rez.RetrospectiveDraftBlock{}
	if timeline := e.timeline(); timeline != nil {
		blocks = append(blocks, *timeline)
	}
	blocks = append(blocks, e.situations()...)
	if changes := e.changes(); changes != nil {
		blocks = append(blocks, *changes)
	}
	if actions := e.actions(); actions != nil {
		blocks = append(blocks, *actions)
	}
	if outcomes := e.outcomes(); outcomes != nil {
		blocks = append(blocks, *outcomes)
	}
	return append(blocks, e.takeaways()...)
}

func (e retrospectiveDraftEvidence) timeline() *rez.RetrospectiveDraftBlock {
	milestones := e.brief.Incident.Edges.Milestones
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

func (e retrospectiveDraftEvidence) situations() []rez.RetrospectiveDraftBlock {
	var blocks []rez.RetrospectiveDraftBlock
	for _, linked := range e.brief.Situations {
		situation := linked.Summary.Situation
		block := e.block(rez.RetrospectiveDraftSituation, "background", situation.Reference()+" "+situation.Title)
		block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesSituation, situation.ID))
		for _, finding := range linked.Summary.Findings {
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

func (e retrospectiveDraftEvidence) changes() *rez.RetrospectiveDraftBlock {
	block := e.block(rez.RetrospectiveDraftChanges, "background", "Changes")
	for _, change := range e.brief.Changes {
		line := e.changeRole(change) + ": " + e.brief.ChangeLabels[change.ID]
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
	for _, linked := range e.brief.Situations {
		for _, revision := range linked.Summary.Proposals {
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

func (e retrospectiveDraftEvidence) actions() *rez.RetrospectiveDraftBlock {
	if len(e.brief.Actions) == 0 {
		return nil
	}
	block := e.block(rez.RetrospectiveDraftActions, "summary", "Actions taken")
	for _, action := range e.brief.Actions {
		line := action.Title
		if action.OccurredAt != nil {
			line = e.time(*action.OccurredAt) + " " + line
		}
		block.Lines = append(block.Lines, line)
		block.Citations = append(block.Citations, e.cite(rez.RetrospectiveDraftCitesAnalysisEntry, action.ID))
	}
	return &block
}

func (e retrospectiveDraftEvidence) outcomes() *rez.RetrospectiveDraftBlock {
	block := e.block(rez.RetrospectiveDraftOutcomes, "summary", "Recovery")
	for _, linked := range e.brief.Situations {
		for _, verification := range linked.Outcomes.Verifications {
			line := fmt.Sprintf("%s: recovery %s", linked.Summary.Situation.Reference(), e.label(string(verification.RecoveryVerdict)))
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
	for _, linked := range e.brief.Situations {
		for _, learning := range linked.Summary.Learnings {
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
