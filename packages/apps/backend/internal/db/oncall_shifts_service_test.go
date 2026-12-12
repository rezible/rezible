package db

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/test"
)

type OncallShiftsServiceSuite struct{ dbTestSuite }

func TestOncallShiftsServiceSuite(t *testing.T) {
	suite.Run(t, &OncallShiftsServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

func (s *OncallShiftsServiceSuite) TestHandoverUpdatesKeepCreationTime() {
	ctx, db := s.SetupTestDatabase()
	client := db.Client(ctx)
	user, userErr := client.User.Query().Only(ctx)
	s.Require().NoError(userErr)
	createRoster := client.OncallRoster.Create().
		SetName("roster").
		SetSlug(uuid.NewString())
	roster, rosterErr := createRoster.Save(ctx)
	s.Require().NoError(rosterErr)
	createShift := client.OncallShift.Create().
		SetUser(user).
		SetRoster(roster).
		SetStartAt(time.Now().Add(-time.Hour)).
		SetEndAt(time.Now().Add(time.Hour))
	shift, shiftErr := createShift.Save(ctx)
	s.Require().NoError(shiftErr)

	service, serviceErr := NewOncallShiftsService(db, nil, nil)
	s.Require().NoError(serviceErr)

	_, createErr := service.GetHandoverForShift(ctx, shift.ID)
	s.Require().NoError(createErr)
	created, createdErr := service.GetHandoverForShift(ctx, shift.ID)
	s.Require().NoError(createdErr)
	s.False(created.CreatedAt.IsZero(), "creation sets the creation time")
	s.False(created.UpdatedAt.Before(created.CreatedAt), "creation sets the modification time")
	s.JSONEq(string(defaultHandoverTemplate), string(created.Contents), "creation fills the template contents")

	update := *created
	update.Contents = []byte(`[{"kind":"regular","header":"Overview"}]`)
	_, editErr := service.UpdateShiftHandover(ctx, &update)
	s.Require().NoError(editErr)
	edited, editedErr := service.GetShiftHandover(ctx, created.ID)
	s.Require().NoError(editedErr)
	s.True(edited.CreatedAt.Equal(created.CreatedAt), "an edit keeps the creation time")
	s.True(edited.UpdatedAt.After(created.UpdatedAt), "an edit advances the modification time")

	s.Require().NoError(service.sendShiftHandoverReminder(ctx, shift.ID))
	reminded, remindedErr := service.GetShiftHandover(ctx, created.ID)
	s.Require().NoError(remindedErr)
	s.True(reminded.ReminderSent)
	s.True(reminded.CreatedAt.Equal(created.CreatedAt), "reminder delivery keeps the creation time")
	s.True(reminded.UpdatedAt.After(edited.UpdatedAt), "reminder delivery advances the modification time")
}
