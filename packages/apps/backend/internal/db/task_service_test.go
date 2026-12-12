package db

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/task"
	"github.com/rezible/rezible/ent/userauthsession"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/test"
)

type TaskServiceSuite struct {
	dbTestSuite
}

func TestTaskServiceSuite(t *testing.T) {
	suite.Run(t, &TaskServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

func (s *TaskServiceSuite) TestFollowUpTasksTrackAnExternalTicket() {
	ctx, tdb := s.SetupTestDatabase()
	client := tdb.Client(ctx)
	userID := client.User.Query().FirstIDX(ctx)
	tenantID, _ := execution.GetContext(ctx).TenantID()
	userCtx := execution.NewUserContext(ctx, &ent.UserAuthSession{UserID: userID, TenantID: tenantID, Role: userauthsession.RoleMember})
	inc := client.Incident.Create().
		SetSystemAnalysis(client.SystemAnalysis.Create().SaveX(ctx)).
		SetNumber(1).
		SetTitle("API outage").
		SaveX(ctx)
	svc, svcErr := NewTaskService(tdb)
	s.Require().NoError(svcErr)

	title := "Alert on pool saturation"
	kind := task.KindDetect
	ticket := "https://issues.example.com/OPS-12"
	params := rez.SetTaskParams{Title: &title, Kind: &kind, IncidentID: &inc.ID, TicketURL: &ticket}
	created, createErr := svc.SetTask(userCtx, uuid.Nil, params)
	s.Require().NoError(createErr)
	s.Equal(&userID, created.CreatorID)
	s.Require().Len(created.Edges.Tickets, 1)
	s.Equal(&ticket, created.Edges.Tickets[0].URL)

	completed := task.StateCompleted
	updated, updateErr := svc.SetTask(userCtx, created.ID, rez.SetTaskParams{State: &completed})
	s.Require().NoError(updateErr)
	s.Equal(task.StateCompleted, updated.State)
	s.Equal(title, updated.Title, "an update changes only what it sets")
	s.Len(updated.Edges.Tickets, 1)

	got, getErr := svc.GetTask(ctx, created.ID)
	s.Require().NoError(getErr)
	s.Len(got.Edges.Tickets, 1, "a task's detail lists its tickets")

	otherTitle := "Document the pool limits"
	other, otherErr := svc.SetTask(userCtx, uuid.Nil, rez.SetTaskParams{Title: &otherTitle, Kind: &kind, IncidentID: &inc.ID})
	s.Require().NoError(otherErr)
	listed, listErr := svc.ListTasks(ctx, rez.ListTasksParams{IncidentID: inc.ID, State: task.StateCompleted})
	s.Require().NoError(listErr)
	s.Require().Len(listed.Data, 1)
	s.Equal(created.ID, listed.Data[0].ID)

	_, anonymousErr := svc.SetTask(ctx, uuid.Nil, rez.SetTaskParams{Title: &title, Kind: &kind})
	s.ErrorIs(anonymousErr, errs.ErrForbidden)
	s.ErrorIs(svc.ArchiveTask(ctx, other.ID), errs.ErrForbidden)
	s.Require().NoError(svc.ArchiveTask(userCtx, other.ID))

	client.Incident.DeleteOneID(inc.ID).ExecX(ctx)
	_, archivedErr := svc.SetTask(userCtx, uuid.Nil, rez.SetTaskParams{Title: &title, Kind: &kind, IncidentID: &inc.ID})
	s.Equal(errs.CodeNotFound, errs.CodeOf(archivedErr), "an archived incident takes no new tasks")

	notALink := "OPS-12"
	_, invalidErr := svc.SetTask(userCtx, uuid.Nil, rez.SetTaskParams{Title: &title, Kind: &kind, TicketURL: &notALink})
	s.Equal(errs.CodeInvalidInput, errs.CodeOf(invalidErr))
}
