package db

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	"github.com/rezible/rezible/ent/task"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
)

type TaskService struct {
	db rez.Database
}

func NewTaskService(db rez.Database) (*TaskService, error) {
	return &TaskService{db: db}, nil
}

func (s *TaskService) ListTasks(ctx context.Context, params rez.ListTasksParams) (*ent.ListResult[ent.Task], error) {
	query := s.db.Client(ctx).Task.Query()
	if params.IncidentID != uuid.Nil {
		query.Where(task.IncidentID(params.IncidentID))
	}
	if params.OwnerID != uuid.Nil {
		query.Where(task.AssigneeID(params.OwnerID))
	}
	if params.SourceEntryID != uuid.Nil {
		query.Where(task.OriginEntryID(params.SourceEntryID))
	}
	if params.State != "" {
		query.Where(task.StateEQ(params.State))
	}
	query.WithTickets().
		WithOriginEntry().
		Order(task.ByCreatedAt(sql.OrderAsc()), task.ByID(sql.OrderAsc()))
	results, queryErr := ent.DoListQuery[ent.Task, *ent.TaskQuery](ctx, query, params.ListParams)
	if queryErr != nil {
		return nil, fmt.Errorf("list incident tasks: %w", queryErr)
	}
	return results, nil
}

func (s *TaskService) GetTask(ctx context.Context, id uuid.UUID) (*ent.Task, error) {
	return s.db.Client(ctx).Task.Query().
		Where(task.ID(id)).
		WithTickets().
		Only(ctx)
}

func (s *TaskService) SetTask(ctx context.Context, id uuid.UUID, params rez.SetTaskParams) (*ent.Task, error) {
	userID, hasUser := execution.GetContext(ctx).UserID()
	if !hasUser {
		return nil, fmt.Errorf("%w: a member changes tasks", errs.ErrForbidden)
	}
	isCreate := id == uuid.Nil
	if params.Title != nil && strings.TrimSpace(*params.Title) == "" {
		return nil, errs.New(errs.CodeInvalidInput, "A task needs a title.")
	}
	if isCreate && (params.Title == nil || params.Kind == nil) {
		return nil, errs.New(errs.CodeInvalidInput, "A task needs a title and a kind.")
	}
	var ticketURL string
	if params.TicketURL != nil {
		parsed, parseErr := url.Parse(strings.TrimSpace(*params.TicketURL))
		if parseErr != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			return nil, errs.New(errs.CodeInvalidInput, "The ticket link must be a web address.")
		}
		ticketURL = parsed.String()
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Task, error) {
		var mut ent.EntityMutator[*ent.Task, *ent.TaskMutation]
		if isCreate {
			mut = tx.Task.Create()
		} else {
			mut = tx.Task.UpdateOneID(id)
		}

		m := mut.Mutation()
		if isCreate {
			m.SetCreatorID(userID)
			if params.IncidentID != nil {
				// Archived incidents are filtered from queries, so this also refuses them.
				exists, existsErr := tx.Incident.Query().Where(incident.ID(*params.IncidentID)).Exist(ctx)
				if existsErr != nil {
					return nil, fmt.Errorf("check task incident: %w", existsErr)
				}
				if !exists {
					return nil, errs.New(errs.CodeNotFound, "The incident does not exist.")
				}
				m.SetIncidentID(*params.IncidentID)
			}
			if params.SourceEntryID != nil {
				m.SetOriginEntryID(*params.SourceEntryID)
			}
		}
		if params.Title != nil {
			m.SetTitle(strings.TrimSpace(*params.Title))
		}
		if params.Description != nil {
			m.SetDescription(*params.Description)
		}
		if params.Kind != nil {
			m.SetKind(*params.Kind)
		}
		if params.State != nil {
			m.SetState(*params.State)
		}
		if params.OwnerID != nil {
			m.SetAssigneeID(*params.OwnerID)
		}
		if params.DueAt != nil {
			m.SetDueAt(*params.DueAt)
		}
		if ticketURL != "" {
			createTicket := tx.Ticket.Create().
				SetTitle(ticketURL).
				SetURL(ticketURL)
			ticket, ticketErr := createTicket.Save(ctx)
			if ticketErr != nil {
				return nil, fmt.Errorf("create task ticket: %w", ticketErr)
			}
			m.AddTicketIDs(ticket.ID)
		}

		saved, saveErr := mut.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save task: %w", saveErr)
		}
		return tx.Task.Query().
			Where(task.ID(saved.ID)).
			WithTickets().
			Only(ctx)
	})
}

func (s *TaskService) ArchiveTask(ctx context.Context, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: task ID required", errs.ErrInvalidInput)
	}
	if _, hasUser := execution.GetContext(ctx).UserID(); !hasUser {
		return fmt.Errorf("%w: a member archives tasks", errs.ErrForbidden)
	}
	return s.db.Client(ctx).Task.DeleteOneID(id).Exec(ctx)
}
