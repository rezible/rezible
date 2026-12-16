package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/errs"

	invf "github.com/rezible/rezible/ent/investigationfinding"
	invfv "github.com/rezible/rezible/ent/investigationfindingversion"
	invh "github.com/rezible/rezible/ent/investigationhypothesis"
	invhv "github.com/rezible/rezible/ent/investigationhypothesisversion"
	invpi "github.com/rezible/rezible/ent/investigationpublicationintent"
	invr "github.com/rezible/rezible/ent/investigationreport"
)

// investigationPublication is what one publication writes, decided under the publishing turn's lock.
type investigationPublication struct {
	kind      invpi.Kind
	outputKey string
	// expectedVersionID is the newest version, or report, of the output; nil for the output's first.
	expectedVersionID *uuid.UUID
	fingerprint       string
	// repeatedID is the output the turn already published with the same fingerprint, returned as is.
	repeatedID *uuid.UUID
}

func (p *investigationPublication) matches(intent *ent.InvestigationPublicationIntent) bool {
	if p.fingerprint != intent.Fingerprint {
		return false
	}
	if p.expectedVersionID == nil || intent.ExpectedVersionID == nil {
		return p.expectedVersionID == nil && intent.ExpectedVersionID == nil
	}
	return *p.expectedVersionID == *intent.ExpectedVersionID
}

type (
	planInvestigationPublicationFn  func(ctx context.Context, current *ent.Investigation, turn *ent.AgentTurn) (*investigationPublication, error)
	applyInvestigationPublicationFn func(ctx context.Context, current *ent.Investigation, turn *ent.AgentTurn, outputID uuid.UUID) error
)

// publishOnce publishes one output of a running turn at most once and returns the ID of what it wrote, or of the
// output an earlier call published for the same logical operation.
//
// The first transaction records the publication intent, with the output ID allocated for it, before anything is
// applied. The second applies the effect and marks the intent committed in the same commit. An attempt that ends
// between the two leaves a pending intent; the attempt that publishes the same output next takes it over and
// writes under the recorded ID. A committed intent returns its output for the same payload and refuses any other.
//
// Both transactions hold the publishing turn's row lock (prepareInvestigationOutputWrite), which serializes the
// turn's parallel publications with each other and with abort, replacement and completion.
func (s *InvestigationService) publishOnce(ctx context.Context, scope rez.InvestigationPublicationScope, plan planInvestigationPublicationFn, apply applyInvestigationPublicationFn) (uuid.UUID, error) {
	type prepared struct {
		intent  *ent.InvestigationPublicationIntent
		receipt *uuid.UUID
	}
	first, prepareErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*prepared, error) {
		current, turn, writeErr := s.prepareInvestigationOutputWrite(ctx, scope)
		if writeErr != nil {
			return nil, writeErr
		}
		publication, planErr := plan(ctx, current, turn)
		if planErr != nil {
			return nil, planErr
		}
		if publication.repeatedID != nil {
			return &prepared{receipt: publication.repeatedID}, nil
		}
		intent, intentErr := s.recordPublicationIntent(ctx, current, turn, scope.AgentTurnAttemptID, publication)
		if intentErr != nil {
			return nil, intentErr
		}
		if intent.CommittedAt != nil {
			return &prepared{receipt: &intent.OutputID}, nil
		}
		return &prepared{intent: intent}, nil
	})
	if prepareErr != nil {
		return uuid.Nil, prepareErr
	}
	if first.receipt != nil {
		return *first.receipt, nil
	}

	intentID := first.intent.ID
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (uuid.UUID, error) {
		current, turn, writeErr := s.prepareInvestigationOutputWrite(ctx, scope)
		if writeErr != nil {
			return uuid.Nil, writeErr
		}
		publication, planErr := plan(ctx, current, turn)
		if planErr != nil {
			return uuid.Nil, planErr
		}
		if publication.repeatedID != nil {
			return *publication.repeatedID, nil
		}
		intent, intentErr := tx.InvestigationPublicationIntent.Get(ctx, intentID)
		if intentErr != nil {
			return uuid.Nil, fmt.Errorf("reload publication intent: %w", intentErr)
		}
		if !publication.matches(intent) {
			return uuid.Nil, fmt.Errorf("%w: the output changed while it was being published", errs.ErrConflict)
		}
		if intent.CommittedAt != nil {
			return intent.OutputID, nil
		}
		if applyErr := apply(ctx, current, turn, intent.OutputID); applyErr != nil {
			return uuid.Nil, applyErr
		}
		commitIntent := tx.InvestigationPublicationIntent.UpdateOneID(intent.ID).
			SetCommittedAt(time.Now())
		if commitErr := commitIntent.Exec(ctx); commitErr != nil {
			return uuid.Nil, fmt.Errorf("commit publication intent: %w", commitErr)
		}
		return intent.OutputID, nil
	})
}

// recordPublicationIntent returns the intent for the publication's logical output, creating it with a new output
// ID when there is none. A pending intent, whether an ended attempt left it or an earlier call of this attempt
// failed to apply it, is taken over with the new payload and keeps its output ID; of two parallel calls for the
// same output, the one that prepared last applies and the other is a conflict. A committed intent refuses a
// different payload.
func (s *InvestigationService) recordPublicationIntent(ctx context.Context, current *ent.Investigation, turn *ent.AgentTurn, attemptID uuid.UUID, publication *investigationPublication) (*ent.InvestigationPublicationIntent, error) {
	client := s.db.Client(ctx)
	expected := invpi.ExpectedVersionIDIsNil()
	if publication.expectedVersionID != nil {
		expected = invpi.ExpectedVersionID(*publication.expectedVersionID)
	}
	queryIntent := client.InvestigationPublicationIntent.Query().
		Where(
			invpi.AgentTurnID(turn.ID),
			invpi.KindEQ(publication.kind),
			invpi.OutputKey(publication.outputKey),
			expected,
		)
	intent, queryErr := queryIntent.Only(ctx)
	if queryErr != nil {
		if !ent.IsNotFound(queryErr) {
			return nil, fmt.Errorf("query publication intent: %w", queryErr)
		}
		createIntent := client.InvestigationPublicationIntent.Create().
			SetInvestigationID(current.ID).
			SetAgentTurnID(turn.ID).
			SetAttemptID(attemptID).
			SetKind(publication.kind).
			SetOutputKey(publication.outputKey).
			SetNillableExpectedVersionID(publication.expectedVersionID).
			SetOutputID(uuid.New()).
			SetFingerprint(publication.fingerprint)
		created, createErr := createIntent.Save(ctx)
		if createErr != nil {
			return nil, fmt.Errorf("record publication intent: %w", createErr)
		}
		return created, nil
	}
	if intent.CommittedAt != nil {
		if intent.Fingerprint != publication.fingerprint {
			return nil, fmt.Errorf("%w: this output was already published with different content", errs.ErrConflict)
		}
		return intent, nil
	}
	if intent.Fingerprint == publication.fingerprint && intent.AttemptID == attemptID {
		return intent, nil
	}
	takeOver := client.InvestigationPublicationIntent.UpdateOneID(intent.ID).
		SetAttemptID(attemptID).
		SetFingerprint(publication.fingerprint)
	taken, takeOverErr := takeOver.Save(ctx)
	if takeOverErr != nil {
		return nil, fmt.Errorf("take over publication intent: %w", takeOverErr)
	}
	return taken, nil
}

// newestInvestigationReportID returns the investigation's newest report, the one a report publication supersedes.
func (s *InvestigationService) newestInvestigationReportID(ctx context.Context, investigationID uuid.UUID) (*uuid.UUID, error) {
	queryNewest := s.db.Client(ctx).InvestigationReport.Query().
		Where(invr.InvestigationID(investigationID)).
		Order(ent.Desc(invr.FieldCreatedAt), ent.Desc(invr.FieldID))
	return s.optionalID(queryNewest.FirstID(ctx))
}

// newestFindingVersionID returns the newest version of the investigation's finding with the key.
func (s *InvestigationService) newestFindingVersionID(ctx context.Context, investigationID uuid.UUID, key string) (*uuid.UUID, error) {
	queryNewest := s.db.Client(ctx).InvestigationFindingVersion.Query().
		Where(invfv.HasFindingWith(invf.InvestigationID(investigationID), invf.Key(key))).
		Order(ent.Desc(invfv.FieldCreatedAt), ent.Desc(invfv.FieldID))
	return s.optionalID(queryNewest.FirstID(ctx))
}

// newestHypothesisVersionID returns the newest version of the investigation's hypothesis with the key.
func (s *InvestigationService) newestHypothesisVersionID(ctx context.Context, investigationID uuid.UUID, key string) (*uuid.UUID, error) {
	queryNewest := s.db.Client(ctx).InvestigationHypothesisVersion.Query().
		Where(invhv.HasHypothesisWith(invh.InvestigationID(investigationID), invh.Key(key))).
		Order(ent.Desc(invhv.FieldCreatedAt), ent.Desc(invhv.FieldID))
	return s.optionalID(queryNewest.FirstID(ctx))
}

func (s *InvestigationService) optionalID(id uuid.UUID, queryErr error) (*uuid.UUID, error) {
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("query newest output version: %w", queryErr)
	}
	return &id, nil
}
