package db

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/team"
	"github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/ent/userpreferences"
)

type UserService struct {
	db rez.Database
}

func NewUserService(db rez.Database) (*UserService, error) {
	s := &UserService{
		db: db,
	}

	return s, nil
}

func (s *UserService) Get(ctx context.Context, p predicate.User) (*ent.User, error) {
	return s.db.Client(ctx).User.Query().Where(p).Only(ctx)
}

func (s *UserService) Set(ctx context.Context, id uuid.UUID, setFn func(*ent.UserMutation)) (*ent.User, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.User, error) {
		var mutator ent.EntityMutator[*ent.User, *ent.UserMutation]

		if id == uuid.Nil {
			mutator = tx.User.Create().SetID(user.DefaultID())
		} else {
			mutator = tx.User.UpdateOneID(id)
		}

		setFn(mutator.Mutation())

		saved, saveErr := mutator.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save: %w", saveErr)
		}
		return saved, nil
	})
}

// GetPreferences returns the user's preferences, or nil when the user has never saved any.
func (s *UserService) GetPreferences(ctx context.Context, userId uuid.UUID) (*ent.UserPreferences, error) {
	prefs, queryErr := s.db.Client(ctx).UserPreferences.Query().
		Where(userpreferences.UserID(userId)).
		Only(ctx)
	if ent.IsNotFound(queryErr) {
		return nil, nil
	}
	return prefs, queryErr
}

// SetPreferences applies setFn to the user's preferences, creating the row on first save.
func (s *UserService) SetPreferences(ctx context.Context, userId uuid.UUID, setFn func(*ent.UserPreferencesMutation)) (*ent.UserPreferences, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.UserPreferences, error) {
		curr, queryErr := tx.UserPreferences.Query().
			Where(userpreferences.UserID(userId)).
			Only(ctx)
		if queryErr != nil && !ent.IsNotFound(queryErr) {
			return nil, queryErr
		}

		var mutator ent.EntityMutator[*ent.UserPreferences, *ent.UserPreferencesMutation]
		if curr != nil {
			mutator = curr.Update()
		} else {
			mutator = tx.UserPreferences.Create().SetUserID(userId)
		}
		setFn(mutator.Mutation())

		saved, saveErr := mutator.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save: %w", saveErr)
		}
		return saved, nil
	})
}

func (s *UserService) List(ctx context.Context, params rez.ListUsersParams) (*ent.ListResult[ent.User], error) {
	query := s.db.Client(ctx).User.Query().
		Order(user.ByID())

	if len(params.Search) > 0 {
		query = query.Where(user.NameContainsFold(params.Search))
	}
	if params.TeamID != uuid.Nil {
		query = query.Where(user.HasTeamsWith(team.ID(params.TeamID)))
	}
	return ent.DoListQuery[ent.User, *ent.UserQuery](ctx, query, params.ListParams)
}
