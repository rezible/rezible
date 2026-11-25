package db

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	obsrc "github.com/rezible/rezible/ent/observationsource"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
)

type ObservationSourceService struct {
	db    rez.Database
	clock rez.Clock
	owner rez.ObservationSourceOwner
}

var _ rez.ObservationSourceService = (*ObservationSourceService)(nil)

func NewObservationSourceService(db rez.Database, clock rez.Clock, owner rez.ObservationSourceOwner) *ObservationSourceService {
	return &ObservationSourceService{db: db, clock: clock, owner: owner}
}

func (s *ObservationSourceService) SetObservationSourceAttention(ctx context.Context, id uuid.UUID, level obsrc.AttentionLevel) (*ent.ObservationSource, error) {
	if levelErr := obsrc.AttentionLevelValidator(level); levelErr != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrInvalidInput, levelErr)
	}
	userID, hasUser := execution.GetContext(ctx).UserID()
	if !hasUser {
		return nil, fmt.Errorf("%w: setting observation source attention requires a user", errs.ErrForbidden)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.ObservationSource, error) {
		// The kind never changes, so it is read before the owner's lock.
		querySource := tx.ObservationSource.Query().
			Where(obsrc.ID(id)).
			Select(obsrc.FieldKind)
		source, sourceErr := querySource.Only(ctx)
		if sourceErr != nil {
			return nil, fmt.Errorf("query observation source: %w", sourceErr)
		}
		if kind := s.owner.ObservationSourceKind(); source.Kind != kind {
			return nil, fmt.Errorf("observation source kind %q is not owned by %q", source.Kind, kind)
		}
		if lockErr := s.owner.LockObservationSourceOwner(ctx, id); lockErr != nil {
			return nil, lockErr
		}
		updateAttention := tx.ObservationSource.Update().
			Where(obsrc.ID(id), obsrc.AttentionLevelNEQ(level)).
			SetAttentionLevel(level).
			SetAttentionSetAt(s.clock.Now()).
			SetAttentionSetByUserID(userID)
		updated, updateErr := updateAttention.Save(ctx)
		if updateErr != nil {
			return nil, fmt.Errorf("update observation source attention: %w", updateErr)
		}
		if updated > 0 {
			if notifyErr := s.owner.NotifyObservationSourceChanged(ctx, id); notifyErr != nil {
				return nil, notifyErr
			}
		}
		return tx.ObservationSource.Get(ctx, id)
	})
}
