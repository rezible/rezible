package db

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	"entgo.io/ent/dialect/sql"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	"github.com/rezible/rezible/ent/predicate"
	sh "github.com/rezible/rezible/ent/systemhazard"

	kne "github.com/rezible/rezible/ent/knowledgeentity"
	lc "github.com/rezible/rezible/ent/learningcontradiction"
	ol "github.com/rezible/rezible/ent/operationallearning"
	ole "github.com/rezible/rezible/ent/operationallearningevidence"
	ols "github.com/rezible/rezible/ent/operationallearningsubject"
	"github.com/rezible/rezible/ent/playbook"
	ri "github.com/rezible/rezible/ent/reviewitem"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	wch "github.com/rezible/rezible/ent/watch"
	wfd "github.com/rezible/rezible/ent/watchfinding"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/learnings"
)

// OperationalLearningService writes operational learnings and recalls them by scope.
type OperationalLearningService struct {
	db        rez.Database
	clock     rez.Clock
	knowledge rez.KnowledgeGraphQueryService
}

var _ rez.OperationalLearningService = (*OperationalLearningService)(nil)

func NewOperationalLearningService(db rez.Database, clock rez.Clock, knowledge rez.KnowledgeGraphQueryService) *OperationalLearningService {
	return &OperationalLearningService{db: db, clock: clock, knowledge: knowledge}
}

const (
	// Every learning written or superseded records a normalized event of this kind, from this namespace.
	learningEventProvider  = "rezible"
	learningEventNamespace = "learnings"
	learningEventKind      = "knowledge_learning"
)

// learningEventAttributes are the attributes of a learning's normalized event.
type learningEventAttributes struct {
	LearningID   uuid.UUID  `json:"learning_id"`
	Kind         ol.Kind    `json:"kind"`
	Origin       ol.Origin  `json:"origin"`
	SupersedesID *uuid.UUID `json:"supersedes_id,omitempty"`
}

func (s *OperationalLearningService) CreateOperationalLearning(ctx context.Context, params rez.CreateOperationalLearningParams) (*ent.OperationalLearning, error) {
	var authorID *uuid.UUID
	switch params.Origin {
	case ol.OriginHuman:
		userID, userErr := s.writingUser(ctx)
		if userErr != nil {
			return nil, userErr
		}
		authorID = &userID
	case ol.OriginObserved, ol.OriginInferred:
		if len(params.Evidence) == 0 {
			return nil, fmt.Errorf("%w: an %s learning needs evidence", errs.ErrInvalidInput, params.Origin)
		}
	default:
		return nil, fmt.Errorf("%w: origin must be observed, inferred or human", errs.ErrInvalidInput)
	}
	content, contentErr := s.normalizeContent(params.OperationalLearningContent)
	if contentErr != nil {
		return nil, contentErr
	}
	evidence, evidenceErr := s.normalizeEvidence(params.Evidence)
	if evidenceErr != nil {
		return nil, evidenceErr
	}

	created, createErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, _ *ent.Client) (*ent.OperationalLearning, error) {
		return s.createLearning(ctx, params.Origin, authorID, content, evidence, nil)
	})
	if createErr != nil {
		return nil, fmt.Errorf("create operational learning: %w", createErr)
	}
	return s.GetOperationalLearning(ctx, created.ID)
}

// createLearning writes a learning, its subjects and evidence, and its normalized event. A human
// learning is confirmed by its author. supersedesID names the learning it replaces, if any.
func (s *OperationalLearningService) createLearning(ctx context.Context, origin ol.Origin, authorID *uuid.UUID, content rez.OperationalLearningContent, evidence []rez.OperationalLearningEvidenceRef, supersedesID *uuid.UUID) (*ent.OperationalLearning, error) {
	client := s.db.Client(ctx)
	now := s.clock.Now()
	createLearning := client.OperationalLearning.Create().
		SetKind(content.Kind).
		SetOrigin(origin).
		SetBody(content.Body).
		SetNillableEnvironmentID(content.EnvironmentID).
		SetNillablePlaybookID(content.PlaybookID).
		SetNillableAuthorUserID(authorID).
		SetLastVerifiedAt(now).
		SetCorroborationCount(len(evidence))
	if content.ApplicabilityConditions != "" {
		createLearning.SetApplicabilityConditions(content.ApplicabilityConditions)
	}
	if authorID != nil {
		createLearning.SetConfirmedAt(now).
			SetConfirmedByUserID(*authorID)
	}
	learning, saveErr := createLearning.Save(ctx)
	if saveErr != nil {
		return nil, fmt.Errorf("save learning: %w", saveErr)
	}

	if len(content.Subjects) > 0 {
		createSubjects := client.OperationalLearningSubject.MapCreateBulk(content.Subjects, func(c *ent.OperationalLearningSubjectCreate, i int) {
			c.SetLearningID(learning.ID).
				SetNillableKnowledgeEntityID(content.Subjects[i].EntityID).
				SetNillableKnowledgeRelationshipID(content.Subjects[i].RelationshipID)
		})
		if subjectsErr := createSubjects.Exec(ctx); subjectsErr != nil {
			return nil, fmt.Errorf("save learning subjects: %w", subjectsErr)
		}
	}
	if len(evidence) > 0 {
		createEvidence := client.OperationalLearningEvidence.MapCreateBulk(evidence, func(c *ent.OperationalLearningEvidenceCreate, i int) {
			ref := evidence[i]
			c.SetLearningID(learning.ID).
				SetObservationKey(ref.ObservationKey).
				SetNillableProviderReadID(ref.ProviderReadID).
				SetNillableKnowledgeEvidenceID(ref.KnowledgeEvidenceID).
				SetNillableSituationID(ref.SituationID).
				SetNillableIncidentID(ref.IncidentID).
				SetNillableChangePointID(ref.ChangePointID).
				SetNillableWatchID(ref.WatchID).
				SetNillableNormalizedEventID(ref.NormalizedEventID).
				SetCitedProviderReadIds(ref.CitedProviderReadIDs).
				SetCitedChangePointIds(ref.CitedChangePointIDs)
		})
		if evidenceErr := createEvidence.Exec(ctx); evidenceErr != nil {
			return nil, fmt.Errorf("save learning evidence: %w", evidenceErr)
		}
	}

	if eventErr := s.recordLearningEvent(ctx, learning, supersedesID, now); eventErr != nil {
		return nil, eventErr
	}
	return learning, nil
}

// recordLearningEvent writes the internal normalized event recording that the learning was written.
func (s *OperationalLearningService) recordLearningEvent(ctx context.Context, learning *ent.OperationalLearning, supersedesID *uuid.UUID, at time.Time) error {
	attributes, encodeErr := json.Marshal(learningEventAttributes{
		LearningID:   learning.ID,
		Kind:         learning.Kind,
		Origin:       learning.Origin,
		SupersedesID: supersedesID,
	})
	if encodeErr != nil {
		return fmt.Errorf("encode learning event: %w", encodeErr)
	}
	eventSource := "system"
	if learning.Origin == ol.OriginHuman {
		eventSource = "user"
	}
	createEvent := s.db.Client(ctx).NormalizedEvent.Create().
		SetKind(learningEventKind).
		SetProvider(learningEventProvider).
		SetProviderNamespace(learningEventNamespace).
		SetProviderEventSource(eventSource).
		SetProviderEventRef(learning.ID.String()).
		SetProviderResourceRef(learning.ID.String()).
		SetAttributes(attributes).
		SetOccurredAt(at).
		SetLastOccurredAt(at).
		SetReceivedAt(at)
	if eventErr := createEvent.Exec(ctx); eventErr != nil {
		return fmt.Errorf("record learning event: %w", eventErr)
	}
	return nil
}

// writingUser returns the person writing or deciding on a learning. Only people confirm, supersede, retire or
// write human learnings.
func (s *OperationalLearningService) writingUser(ctx context.Context) (uuid.UUID, error) {
	exec := execution.GetContext(ctx)
	userID, hasUser := exec.UserID()
	if !exec.IsUser() || !hasUser || userID == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%w: only a person can do this to an operational learning", errs.ErrForbidden)
	}
	return userID, nil
}

// normalizeContent validates a learning's content within the server limits, trimming its text. Duplicate subjects
// are dropped.
func (s *OperationalLearningService) normalizeContent(content rez.OperationalLearningContent) (rez.OperationalLearningContent, error) {
	if ol.KindValidator(content.Kind) != nil {
		return content, fmt.Errorf("%w: kind must be caveat, failure_pattern, verified_resolution, expected_behavior, procedure or note", errs.ErrInvalidInput)
	}
	content.Body = strings.TrimSpace(content.Body)
	if bodyLength := len([]rune(content.Body)); bodyLength == 0 || bodyLength > learnings.MaxBodyLength {
		return content, fmt.Errorf("%w: a learning's body must have 1 to %d characters", errs.ErrInvalidInput, learnings.MaxBodyLength)
	}
	content.ApplicabilityConditions = strings.TrimSpace(content.ApplicabilityConditions)
	if len([]rune(content.ApplicabilityConditions)) > learnings.MaxBodyLength {
		return content, fmt.Errorf("%w: applicability conditions must have at most %d characters", errs.ErrInvalidInput, learnings.MaxBodyLength)
	}
	if content.PlaybookID != nil && content.Kind != ol.KindProcedure {
		return content, fmt.Errorf("%w: only a procedure links to a playbook", errs.ErrInvalidInput)
	}

	subjects := make([]rez.OperationalLearningSubjectRef, 0, len(content.Subjects))
	seenSubjects := mapset.NewSet[uuid.UUID]()
	for _, subject := range content.Subjects {
		var id uuid.UUID
		switch {
		case subject.EntityID != nil && subject.RelationshipID == nil:
			id = *subject.EntityID
		case subject.RelationshipID != nil && subject.EntityID == nil:
			id = *subject.RelationshipID
		default:
			return content, fmt.Errorf("%w: a subject is one entity or one relationship", errs.ErrInvalidInput)
		}
		if seenSubjects.Add(id) {
			subjects = append(subjects, subject)
		}
	}
	if len(subjects) > learnings.MaxSubjects {
		return content, fmt.Errorf("%w: a learning has at most %d subjects", errs.ErrInvalidInput, learnings.MaxSubjects)
	}
	if len(subjects) == 0 {
		return content, fmt.Errorf("%w: a learning is about at least one entity or relationship", errs.ErrInvalidInput)
	}
	content.Subjects = subjects
	return content, nil
}

// normalizeEvidence validates each evidence reference names exactly one record and an observation key, and drops
// repeats of an observation key, which count once.
func (s *OperationalLearningService) normalizeEvidence(refs []rez.OperationalLearningEvidenceRef) ([]rez.OperationalLearningEvidenceRef, error) {
	evidence := make([]rez.OperationalLearningEvidenceRef, 0, len(refs))
	seenKeys := mapset.NewSet[string]()
	for _, ref := range refs {
		ref.ObservationKey = strings.TrimSpace(ref.ObservationKey)
		if ref.ObservationKey == "" {
			return nil, fmt.Errorf("%w: evidence needs an observation key", errs.ErrInvalidInput)
		}
		set := 0
		for _, id := range []*uuid.UUID{ref.ProviderReadID, ref.KnowledgeEvidenceID, ref.SituationID, ref.IncidentID, ref.ChangePointID, ref.WatchID, ref.NormalizedEventID} {
			if id != nil {
				set++
			}
		}
		if set != 1 {
			return nil, fmt.Errorf("%w: evidence references exactly one record", errs.ErrInvalidInput)
		}
		if ref.CitedProviderReadIDs == nil {
			ref.CitedProviderReadIDs = []uuid.UUID{}
		}
		if ref.CitedChangePointIDs == nil {
			ref.CitedChangePointIDs = []uuid.UUID{}
		}
		if seenKeys.Add(ref.ObservationKey) {
			evidence = append(evidence, ref)
		}
	}
	return evidence, nil
}

// learningQuery loads learnings with their subjects, evidence with the situation, incident or watch
// report it names, contradictions with their extraction runs, pending review with its flagging user, playbook
// title and environment.
func (s *OperationalLearningService) learningQuery(ctx context.Context) *ent.OperationalLearningQuery {
	return s.db.Client(ctx).OperationalLearning.Query().
		WithSubjects(func(q *ent.OperationalLearningSubjectQuery) {
			q.WithKnowledgeEntity().
				WithKnowledgeRelationship(func(q *ent.KnowledgeRelationshipQuery) {
					q.WithSourceEntity().
						WithTargetEntity()
				})
		}).
		WithEvidence(func(q *ent.OperationalLearningEvidenceQuery) {
			q.WithSituation().
				WithIncident()
		}).
		WithContradictions(func(q *ent.LearningContradictionQuery) {
			q.WithExtractionRun().
				Order(lc.ByCreatedAt(sql.OrderDesc()), lc.ByID())
		}).
		WithReviewItems(func(q *ent.ReviewItemQuery) {
			q.Where(ri.StatusEQ(ri.StatusPending)).
				WithFlaggedBy()
		}).
		WithPlaybook(func(q *ent.PlaybookQuery) {
			q.Select(playbook.FieldTitle)
		}).
		WithEnvironment()
}

func (s *OperationalLearningService) GetOperationalLearning(ctx context.Context, id uuid.UUID) (*ent.OperationalLearning, error) {
	return s.learningQuery(ctx).
		Where(ol.ID(id)).
		Only(ctx)
}

func (s *OperationalLearningService) ListOperationalLearnings(ctx context.Context, params rez.ListOperationalLearningsParams) (*ent.ListResult[ent.OperationalLearning], error) {
	query := s.learningQuery(ctx).
		Order(ol.ByLastVerifiedAt(params.GetOrder()), ol.ByID(params.GetOrder()))
	if params.EntityID != nil {
		query.Where(ol.HasSubjectsWith(ols.KnowledgeEntityID(*params.EntityID)))
	}
	if params.RelationshipID != nil {
		query.Where(ol.HasSubjectsWith(ols.KnowledgeRelationshipID(*params.RelationshipID)))
	}
	if params.SituationID != nil {
		// The watches are those whose findings the situation observes now, as its outcomes are listed, so a
		// merge moves their learnings with the observation.
		query.Where(ol.HasEvidenceWith(ole.Or(
			ole.SituationID(*params.SituationID),
			ole.HasWatchWith(wch.HasFindingWith(wfd.HasSituationObservationsWith(sitobs.SituationID(*params.SituationID)))),
		)))
	}
	if len(params.Statuses) > 0 {
		query.Where(ol.StatusIn(params.Statuses...))
	}
	return ent.DoListQuery[ent.OperationalLearning, *ent.OperationalLearningQuery](ctx, query, params.ListParams)
}

// ConfirmOperationalLearning sets or refreshes the learning's confirmation and ends its dispute. Its origin
// stays.
func (s *OperationalLearningService) ConfirmOperationalLearning(ctx context.Context, id uuid.UUID) (*ent.OperationalLearning, error) {
	userID, userErr := s.writingUser(ctx)
	if userErr != nil {
		return nil, userErr
	}
	confirmErr := s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		learning, lockErr := s.lockActiveLearning(ctx, id)
		if lockErr != nil {
			return lockErr
		}
		confirm := tx.OperationalLearning.UpdateOne(learning).
			SetConfirmedAt(s.clock.Now()).
			SetConfirmedByUserID(userID).
			ClearDisputedAt()
		if updateErr := confirm.Exec(ctx); updateErr != nil {
			return updateErr
		}
		return s.resolvePendingReview(ctx, id, userID, "")
	})
	if confirmErr != nil {
		return nil, fmt.Errorf("confirm operational learning: %w", confirmErr)
	}
	return s.GetOperationalLearning(ctx, id)
}

// RetireOperationalLearning retires the learning without replacing it, which ends any dispute with it.
func (s *OperationalLearningService) RetireOperationalLearning(ctx context.Context, params rez.RetireOperationalLearningParams) (*ent.OperationalLearning, error) {
	userID, userErr := s.writingUser(ctx)
	if userErr != nil {
		return nil, userErr
	}
	reason := strings.TrimSpace(params.Reason)
	if len([]rune(reason)) > learnings.MaxBodyLength {
		return nil, fmt.Errorf("%w: a retirement reason has at most %d characters", errs.ErrInvalidInput, learnings.MaxBodyLength)
	}
	retireErr := s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		learning, lockErr := s.lockActiveLearning(ctx, params.ID)
		if lockErr != nil {
			return lockErr
		}
		retire := tx.OperationalLearning.UpdateOne(learning).
			SetStatus(ol.StatusRetired).
			SetRetiredAt(s.clock.Now()).
			SetRetiredByUserID(userID).
			ClearDisputedAt()
		if reason != "" {
			retire.SetRetiredReason(reason)
		}
		if updateErr := retire.Exec(ctx); updateErr != nil {
			return updateErr
		}
		return s.resolvePendingReview(ctx, params.ID, userID, reason)
	})
	if retireErr != nil {
		return nil, fmt.Errorf("retire operational learning: %w", retireErr)
	}
	return s.GetOperationalLearning(ctx, params.ID)
}

// SupersedeOperationalLearning replaces an active learning with a new one the context's user writes and confirms.
// The old learning keeps its text, evidence and confirmation, so citations of it stay pinned to what they cited;
// its dispute ends with it.
func (s *OperationalLearningService) SupersedeOperationalLearning(ctx context.Context, params rez.SupersedeOperationalLearningParams) (*ent.OperationalLearning, error) {
	userID, userErr := s.writingUser(ctx)
	if userErr != nil {
		return nil, userErr
	}
	content, contentErr := s.normalizeContent(params.Content)
	if contentErr != nil {
		return nil, contentErr
	}
	replacement, supersedeErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.OperationalLearning, error) {
		old, lockErr := s.lockActiveLearning(ctx, params.ID)
		if lockErr != nil {
			return nil, lockErr
		}
		return s.supersedeLocked(ctx, old, content, userID)
	})
	if supersedeErr != nil {
		return nil, fmt.Errorf("supersede operational learning: %w", supersedeErr)
	}
	return s.GetOperationalLearning(ctx, replacement.ID)
}

// lockActiveLearning locks the learning's row, so a concurrent confirm, retire, supersede or flag waits and then
// sees what this one left, and refuses one that is no longer active.
func (s *OperationalLearningService) lockActiveLearning(ctx context.Context, id uuid.UUID) (*ent.OperationalLearning, error) {
	lockLearning := s.db.Client(ctx).OperationalLearning.Query().
		Where(ol.ID(id)).
		ForUpdate()
	learning, lockErr := lockLearning.Only(ctx)
	if lockErr != nil {
		if ent.IsNotFound(lockErr) {
			return nil, fmt.Errorf("%w: operational learning", errs.ErrNotFound)
		}
		return nil, fmt.Errorf("lock operational learning: %w", lockErr)
	}
	if learning.Status != ol.StatusActive {
		return nil, fmt.Errorf("%w: only an active learning can be changed", errs.ErrConflict)
	}
	return learning, nil
}

// supersedeLocked replaces the locked, active learning with new content the user writes and confirms, and resolves
// its pending review.
func (s *OperationalLearningService) supersedeLocked(ctx context.Context, old *ent.OperationalLearning, content rez.OperationalLearningContent, userID uuid.UUID) (*ent.OperationalLearning, error) {
	created, createErr := s.createLearning(ctx, ol.OriginHuman, &userID, content, nil, &old.ID)
	if createErr != nil {
		return nil, createErr
	}
	markSuperseded := s.db.Client(ctx).OperationalLearning.UpdateOne(old).
		SetStatus(ol.StatusSuperseded).
		SetSupersededByID(created.ID).
		ClearDisputedAt()
	if markErr := markSuperseded.Exec(ctx); markErr != nil {
		return nil, fmt.Errorf("mark learning superseded: %w", markErr)
	}
	if resolveErr := s.resolvePendingReview(ctx, old.ID, userID, ""); resolveErr != nil {
		return nil, resolveErr
	}
	return created, nil
}

// recallCandidateLimit is the most learnings a recall ranks. Learnings matching more are cut by verification
// time before ranking.
const recallCandidateLimit = 500

// recallScope is a recall's normalized scope.
type recallScope struct {
	entityIDs       mapset.Set[uuid.UUID]
	dependencyIDs   mapset.Set[uuid.UUID]
	relationshipIDs mapset.Set[uuid.UUID]
}

func (r recallScope) empty() bool {
	return r.entityIDs.IsEmpty() && r.relationshipIDs.IsEmpty()
}

// SearchOperationalMemory recalls the active learnings a coding agent asks for: by text, and about the services it
// names and their dependencies.
func (s *OperationalLearningService) SearchOperationalMemory(ctx context.Context, params rez.SearchOperationalMemoryParams) (*rez.OperationalMemoryRecall, error) {
	recallParams := rez.RecallOperationalMemoryParams{
		IncludeDependencies: true,
		EnvironmentID:       params.EnvironmentID,
		Query:               strings.TrimSpace(params.Query),
		Limit:               rezai.MaxRecalledLearnings,
	}
	for _, ref := range params.Services {
		service, resolveErr := s.knowledge.ResolveService(ctx, ref)
		if resolveErr != nil {
			return nil, resolveErr
		}
		recallParams.EntityIDs = append(recallParams.EntityIDs, service.ID)
	}
	if recallParams.Query == "" && len(recallParams.EntityIDs) == 0 {
		return nil, errs.New(errs.CodeInvalidInput, "give a query or services")
	}
	return s.RecallOperationalMemory(ctx, recallParams)
}

// RecallOperationalMemory returns the learnings that match the scope, best first. It is the one lookup of
// operational memory: agent tools, the API and the memory search all recall through it.
func (s *OperationalLearningService) RecallOperationalMemory(ctx context.Context, params rez.RecallOperationalMemoryParams) (*rez.OperationalMemoryRecall, error) {
	limit := params.Limit
	if limit == 0 {
		limit = learnings.DefaultRecallLimit
	}
	if limit < 0 || limit > learnings.MaxRecallLimit {
		return nil, fmt.Errorf("%w: limit must be from 1 to %d", errs.ErrInvalidInput, learnings.MaxRecallLimit)
	}
	query := strings.TrimSpace(params.Query)
	scope, scopeErr := s.recallScope(ctx, params)
	if scopeErr != nil {
		return nil, scopeErr
	}
	if scope.empty() && query == "" {
		return nil, fmt.Errorf("%w: name an entity, relationship or query to recall", errs.ErrInvalidInput)
	}

	candidates := s.learningQuery(ctx).
		Order(ol.ByLastVerifiedAt(sql.OrderDesc()), ol.ByID()).
		Limit(recallCandidateLimit)
	if !params.IncludeInactive {
		candidates.Where(ol.StatusEQ(ol.StatusActive))
	}
	// A learning about a withdrawn entity or relationship is hidden until its subject returns.
	candidates.Where(ol.Not(ol.HasSubjectsWith(ols.Or(
		ols.HasKnowledgeEntityWith(kne.WithdrawnAtNotNil()),
		ols.HasKnowledgeRelationshipWith(knr.WithdrawnAtNotNil()),
	))))
	if params.EnvironmentID != nil {
		candidates.Where(ol.Or(ol.EnvironmentIDIsNil(), ol.EnvironmentID(*params.EnvironmentID)))
	}
	if len(params.Kinds) > 0 {
		candidates.Where(ol.KindIn(params.Kinds...))
	}
	if !scope.empty() {
		candidates.Where(s.scopePredicate(scope))
	}
	if query != "" {
		candidates.Where(s.bodyMatches(query))
	}
	recalled, queryErr := candidates.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query recalled learnings: %w", queryErr)
	}

	type ranked struct {
		recalled rez.RecalledOperationalLearning
		rank     learnings.Rank
	}
	matches := make([]ranked, 0, len(recalled))
	for _, learning := range recalled {
		match, specificity, matched := s.matchLearning(learning, scope)
		if !matched {
			continue
		}
		rank := learnings.Rank{
			Specificity:        specificity,
			EnvironmentExact:   params.EnvironmentID != nil && learning.EnvironmentID != nil,
			Confirmed:          learning.ConfirmedAt != nil,
			Clean:              learning.DisputedAt == nil,
			LastVerifiedAt:     learning.LastVerifiedAt,
			CorroborationCount: learning.CorroborationCount,
			ID:                 learning.ID,
		}
		matches = append(matches, ranked{recalled: rez.RecalledOperationalLearning{Learning: learning, Match: match}, rank: rank})
	}
	slices.SortFunc(matches, func(a, b ranked) int {
		return a.rank.Compare(b.rank)
	})

	// A candidate query that hit its limit may have left out a better match, so the result is cut.
	cut := len(matches) > limit || len(recalled) == recallCandidateLimit
	result := &rez.OperationalMemoryRecall{Cut: cut}
	matches = matches[:min(len(matches), limit)]
	result.Learnings = make([]rez.RecalledOperationalLearning, len(matches))
	for index, match := range matches {
		result.Learnings[index] = match.recalled
	}
	if hazardsErr := s.attachHazards(ctx, result.Learnings); hazardsErr != nil {
		return nil, hazardsErr
	}
	return result, nil
}

// recallScope normalizes the recall's entities and relationships, following the redirects merges left, and
// finds the entities its entities depend on when dependencies are included. An ID that names nothing the tenant
// can read stays as it is and matches no learning.
func (s *OperationalLearningService) recallScope(ctx context.Context, params rez.RecallOperationalMemoryParams) (recallScope, error) {
	scope := recallScope{
		entityIDs:       mapset.NewSet[uuid.UUID](),
		dependencyIDs:   mapset.NewSet[uuid.UUID](),
		relationshipIDs: mapset.NewSet[uuid.UUID](),
	}
	client := s.db.Client(ctx)
	for _, entityID := range params.EntityIDs {
		canonicalID, canonicalErr := ent.CanonicalKnowledgeEntityID(ctx, client, entityID)
		if canonicalErr != nil {
			return scope, fmt.Errorf("resolve recalled entity: %w", canonicalErr)
		}
		scope.entityIDs.Add(canonicalID)
	}
	for _, relationshipID := range params.RelationshipIDs {
		canonicalID, canonicalErr := ent.CanonicalKnowledgeRelationshipID(ctx, client, relationshipID)
		if canonicalErr != nil {
			return scope, fmt.Errorf("resolve recalled relationship: %w", canonicalErr)
		}
		scope.relationshipIDs.Add(canonicalID)
	}
	if !params.IncludeDependencies || scope.entityIDs.IsEmpty() {
		return scope, nil
	}
	neighbours, neighboursErr := s.knowledge.ListNeighbours(ctx, scope.entityIDs.ToSlice(), 0)
	if neighboursErr != nil {
		return scope, fmt.Errorf("list scope neighbours: %w", neighboursErr)
	}
	for _, neighbour := range neighbours {
		if neighbour.DependsOn && !scope.entityIDs.Contains(neighbour.Neighbour.ID) {
			scope.dependencyIDs.Add(neighbour.Neighbour.ID)
		}
	}
	return scope, nil
}

// scopePredicate matches learnings about one of the scope's entities, dependencies or relationships.
func (s *OperationalLearningService) scopePredicate(scope recallScope) predicate.OperationalLearning {
	var matches []predicate.OperationalLearning
	if subjectEntities := scope.entityIDs.Union(scope.dependencyIDs); !subjectEntities.IsEmpty() {
		matches = append(matches, ol.HasSubjectsWith(ols.KnowledgeEntityIDIn(subjectEntities.ToSlice()...)))
	}
	if !scope.relationshipIDs.IsEmpty() {
		matches = append(matches, ol.HasSubjectsWith(ols.KnowledgeRelationshipIDIn(scope.relationshipIDs.ToSlice()...)))
	}
	return ol.Or(matches...)
}

// bodyMatches matches learnings whose body PostgreSQL's English full-text search matches the query, written as a
// web search. Ent has no full-text predicate, so this is raw SQL.
func (s *OperationalLearningService) bodyMatches(query string) predicate.OperationalLearning {
	return func(selector *sql.Selector) {
		selector.Where(sql.P(func(b *sql.Builder) {
			b.WriteString("to_tsvector('english', ").
				WriteString(selector.C(ol.FieldBody)).
				WriteString(") @@ websearch_to_tsquery('english', ").
				Arg(query).
				WriteString(")")
		}))
	}
}

// matchLearning says how a loaded learning matched the scope and how specifically.
func (s *OperationalLearningService) matchLearning(learning *ent.OperationalLearning, scope recallScope) (rez.OperationalLearningMatch, learnings.Specificity, bool) {
	var match rez.OperationalLearningMatch
	if scope.empty() {
		match.TextOnly = true
		return match, learnings.SpecificityText, true
	}
	dependencyOnly := false
	for _, subject := range learning.Edges.Subjects {
		switch {
		case subject.KnowledgeEntityID != nil && scope.entityIDs.Contains(*subject.KnowledgeEntityID):
			match.EntityIDs = append(match.EntityIDs, *subject.KnowledgeEntityID)
		case subject.KnowledgeEntityID != nil && scope.dependencyIDs.Contains(*subject.KnowledgeEntityID):
			match.EntityIDs = append(match.EntityIDs, *subject.KnowledgeEntityID)
			dependencyOnly = true
		case subject.KnowledgeRelationshipID != nil && scope.relationshipIDs.Contains(*subject.KnowledgeRelationshipID):
			match.RelationshipIDs = append(match.RelationshipIDs, *subject.KnowledgeRelationshipID)
		}
	}
	direct := len(match.RelationshipIDs) > 0
	for _, entityID := range match.EntityIDs {
		if scope.entityIDs.Contains(entityID) {
			direct = true
		}
	}

	switch {
	case direct:
		return match, learnings.SpecificityDirect, true
	case dependencyOnly:
		match.Dependency = true
		return match, learnings.SpecificityDependency, true
	default:
		return match, 0, false
	}
}

// attachHazards attaches the tracked hazards that are subjects of each recalled learning.
func (s *OperationalLearningService) attachHazards(ctx context.Context, recalled []rez.RecalledOperationalLearning) error {
	entityIDs := mapset.NewSet[uuid.UUID]()
	for _, item := range recalled {
		for _, subject := range item.Learning.Edges.Subjects {
			if subject.KnowledgeEntityID != nil {
				entityIDs.Add(*subject.KnowledgeEntityID)
			}
		}
	}
	if entityIDs.IsEmpty() {
		return nil
	}
	queryHazards := s.db.Client(ctx).SystemHazard.Query().
		Where(sh.KnowledgeEntityIDIn(entityIDs.ToSlice()...))
	hazards, hazardsErr := queryHazards.All(ctx)
	if hazardsErr != nil {
		return fmt.Errorf("query hazards of recalled learnings: %w", hazardsErr)
	}
	hazardsByEntity := make(map[uuid.UUID]*ent.SystemHazard, len(hazards))
	for _, hazard := range hazards {
		if hazard.KnowledgeEntityID != nil {
			hazardsByEntity[*hazard.KnowledgeEntityID] = hazard
		}
	}
	for index, item := range recalled {
		for _, subject := range item.Learning.Edges.Subjects {
			if subject.KnowledgeEntityID == nil {
				continue
			}
			if hazard, found := hazardsByEntity[*subject.KnowledgeEntityID]; found {
				recalled[index].Hazards = append(recalled[index].Hazards, hazard)
			}
		}
	}
	return nil
}

// resolvePendingReview resolves the learning's pending review with the member who changed the learning, when, and
// their note, in the caller's transaction after it changed the learning. A learning with no pending review records
// nothing.
func (s *OperationalLearningService) resolvePendingReview(ctx context.Context, learningID, userID uuid.UUID, note string) error {
	pending, pendingErr := s.pendingReview(ctx, learningID)
	if pendingErr != nil || pending == nil {
		return pendingErr
	}
	resolve := s.db.Client(ctx).ReviewItem.UpdateOne(pending).
		SetStatus(ri.StatusResolved).
		SetResolvedByUserID(userID).
		SetResolvedAt(s.clock.Now())
	if note != "" {
		resolve.SetResolutionNote(note)
	}
	if resolveErr := resolve.Exec(ctx); resolveErr != nil {
		return fmt.Errorf("resolve review: %w", resolveErr)
	}
	return nil
}

func (s *OperationalLearningService) AcceptProposedOperationalLearning(ctx context.Context, params rez.AcceptProposedOperationalLearningParams) (*ent.OperationalLearning, error) {
	id := params.ID
	userID, userErr := s.writingUser(ctx)
	if userErr != nil {
		return nil, userErr
	}
	replacement, acceptErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.OperationalLearning, error) {
		if _, lockErr := s.lockActiveLearning(ctx, id); lockErr != nil {
			return nil, lockErr
		}
		old, getErr := s.GetOperationalLearning(ctx, id)
		if getErr != nil {
			return nil, fmt.Errorf("get operational learning: %w", getErr)
		}
		body, proposed := learnings.LearningProposedReplacement(old)
		if !proposed {
			return nil, errs.Wrap(errs.ErrConflict, errs.CodeConflict, "Nothing proposed a replacement for this learning.")
		}
		if body != params.ExpectedBody {
			return nil, errs.Wrap(errs.ErrConflict, errs.CodeConflict, "A newer replacement was proposed since this one was shown. Review it again.")
		}
		content, contentErr := s.normalizeContent(s.replacementContent(old, body))
		if contentErr != nil {
			return nil, contentErr
		}
		return s.supersedeLocked(ctx, old, content, userID)
	})
	if acceptErr != nil {
		return nil, fmt.Errorf("accept proposed operational learning: %w", acceptErr)
	}
	return s.GetOperationalLearning(ctx, replacement.ID)
}

// replacementContent is the learning's kind and scope with a new body.
func (s *OperationalLearningService) replacementContent(learning *ent.OperationalLearning, body string) rez.OperationalLearningContent {
	content := rez.OperationalLearningContent{
		Kind:          learning.Kind,
		Body:          body,
		EnvironmentID: learning.EnvironmentID,
		PlaybookID:    learning.PlaybookID,
	}
	if learning.ApplicabilityConditions != nil {
		content.ApplicabilityConditions = *learning.ApplicabilityConditions
	}
	for _, subject := range learning.Edges.Subjects {
		content.Subjects = append(content.Subjects, rez.OperationalLearningSubjectRef{
			EntityID:       subject.KnowledgeEntityID,
			RelationshipID: subject.KnowledgeRelationshipID,
		})
	}
	return content
}

func (s *OperationalLearningService) FlagOperationalLearning(ctx context.Context, params rez.FlagOperationalLearningParams) (*ent.OperationalLearning, error) {
	userID, userErr := s.writingUser(ctx)
	if userErr != nil {
		return nil, userErr
	}
	rationale := strings.TrimSpace(params.Rationale)
	proposedBody := strings.TrimSpace(params.ProposedBody)
	if len([]rune(rationale)) > learnings.MaxBodyLength || len([]rune(proposedBody)) > learnings.MaxBodyLength {
		return nil, fmt.Errorf("%w: a flag's rationale and proposed text have at most %d characters each", errs.ErrInvalidInput, learnings.MaxBodyLength)
	}
	flagErr := s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		learning, lockErr := s.lockActiveLearning(ctx, params.ID)
		if lockErr != nil {
			return lockErr
		}
		if learning.DisputedAt == nil {
			dispute := tx.OperationalLearning.UpdateOne(learning).
				SetDisputedAt(s.clock.Now())
			if disputeErr := dispute.Exec(ctx); disputeErr != nil {
				return fmt.Errorf("dispute learning: %w", disputeErr)
			}
		}
		pending, pendingErr := s.pendingReview(ctx, learning.ID)
		if pendingErr != nil {
			return pendingErr
		}
		// A learning already flagged keeps its first flag: it is already waiting for review. A review opened by
		// contradictions takes the flag.
		if pending != nil {
			if pending.FlaggedByUserID != nil {
				return nil
			}
			updateFlag := tx.ReviewItem.UpdateOne(pending).
				SetFlaggedByUserID(userID)
			if rationale != "" {
				updateFlag.SetFlagRationale(rationale)
			}
			if proposedBody != "" {
				updateFlag.SetFlagProposedBody(proposedBody)
			}
			return updateFlag.Exec(ctx)
		}
		createFlag := tx.ReviewItem.Create().
			SetOperationalLearningID(learning.ID).
			SetFlaggedByUserID(userID)
		if rationale != "" {
			createFlag.SetFlagRationale(rationale)
		}
		if proposedBody != "" {
			createFlag.SetFlagProposedBody(proposedBody)
		}
		return createFlag.Exec(ctx)
	})
	if flagErr != nil {
		return nil, fmt.Errorf("flag operational learning: %w", flagErr)
	}
	return s.GetOperationalLearning(ctx, params.ID)
}

func (s *OperationalLearningService) ReviewContradictedLearning(ctx context.Context, id uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// The row lock orders this with a member's confirm, supersede or retire, which resolves the pending review.
		lockLearning := tx.OperationalLearning.Query().
			Where(ol.ID(id)).
			ForUpdate()
		learning, lockErr := lockLearning.Only(ctx)
		if lockErr != nil {
			return fmt.Errorf("lock operational learning: %w", lockErr)
		}
		if learning.Status != ol.StatusActive || learning.DisputedAt == nil {
			return nil
		}
		pending, pendingErr := s.pendingReview(ctx, learning.ID)
		if pendingErr != nil || pending != nil {
			return pendingErr
		}
		return tx.ReviewItem.Create().
			SetOperationalLearningID(learning.ID).
			Exec(ctx)
	})
}

// pendingReview returns the learning's pending review item, or nil.
func (s *OperationalLearningService) pendingReview(ctx context.Context, learningID uuid.UUID) (*ent.ReviewItem, error) {
	pending, queryErr := s.db.Client(ctx).ReviewItem.Query().
		Where(ri.OperationalLearningID(learningID), ri.StatusEQ(ri.StatusPending)).
		Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query pending review: %w", queryErr)
	}
	return pending, nil
}
