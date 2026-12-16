package db

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentturn"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	provread "github.com/rezible/rezible/ent/providerread"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/test"
)

type ProviderReadServiceSuite struct {
	dbTestSuite
}

func TestProviderReadServiceSuite(t *testing.T) {
	suite.Run(t, &ProviderReadServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// providerReadServiceFixture holds the database the ProviderReadServiceSuite tests use.
type providerReadServiceFixture struct {
	s   *ProviderReadServiceSuite
	tdb rez.Database
}

func (s *ProviderReadServiceSuite) newProviderReadServiceFixture(ctx context.Context, tdb rez.Database) *providerReadServiceFixture {
	return &providerReadServiceFixture{s: s, tdb: tdb}
}

// runningTurn creates an agent session with one running turn, and a service its reads are of.
func (f *providerReadServiceFixture) runningTurn(ctx context.Context) (*ent.AgentTurn, uuid.UUID, uuid.UUID) {
	client := f.tdb.Client(ctx)
	createSession := client.AgentSession.Create().
		SetAgentName("investigation").
		SetInput([]byte(`{"query":"Why is checkout failing?"}`))
	session, sessionErr := createSession.Save(ctx)
	f.s.Require().NoError(sessionErr)
	createTurn := client.AgentTurn.Create().
		SetID(uuid.New()).
		SetAgentSessionID(session.ID).
		SetSequence(1).
		SetAttemptID(uuid.New()).
		SetRiverJobID(1).
		SetStatus(agentturn.StatusRunning)
	turn, turnErr := createTurn.Save(ctx)
	f.s.Require().NoError(turnErr)
	createService := client.KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service")
	service, serviceErr := createService.Save(ctx)
	f.s.Require().NoError(serviceErr)
	return turn, service.ID, f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID
}

func (s *ProviderReadServiceSuite) startParams(turn *ent.AgentTurn, serviceID, integrationID uuid.UUID) rez.StartProviderReadParams {
	return rez.StartProviderReadParams{
		AgentTurnID:        turn.ID,
		AgentTurnAttemptID: *turn.AttemptID,
		ToolName:           "search_logs",
		SubjectEntityID:    &serviceID,
		IntegrationID:      integrationID,
		Input:              json.RawMessage(`{"start":"2026-06-01T10:00:00Z","end":"2026-06-01T11:00:00Z"}`),
	}
}

func (s *ProviderReadServiceSuite) TestProviderReadBudgetCountsAcrossAttempts() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderReadServiceFixture(ctx, tdb)
	service := NewProviderReadService(tdb, test.NewClock(time.Now()))
	turn, serviceID, integrationID := f.runningTurn(ctx)
	params := s.startParams(turn, serviceID, integrationID)

	// Reads up to the budget start, and the next is refused.
	for i := range rezai.MaxProviderReadsPerTurn {
		_, used, startErr := service.StartProviderRead(ctx, params)
		s.Require().NoError(startErr)
		s.Equal(i+1, used)
	}
	_, _, overErr := service.StartProviderRead(ctx, params)
	s.Require().ErrorIs(overErr, rezai.ErrToolRefused)

	// A resumed attempt of the same turn sees the reads its earlier attempts made, including those left running.
	updateTurn := tdb.Client(ctx).AgentTurn.UpdateOneID(turn.ID).
		SetStatus(agentturn.StatusFailed)
	s.Require().NoError(updateTurn.Exec(ctx))
	resumeTurn := tdb.Client(ctx).AgentTurn.UpdateOneID(turn.ID).
		SetStatus(agentturn.StatusRunning)
	s.Require().NoError(resumeTurn.Exec(ctx))
	used, countErr := service.CountTurnProviderReads(ctx, turn.ID)
	s.Require().NoError(countErr)
	s.Equal(rezai.MaxProviderReadsPerTurn, used)
	_, _, resumedErr := service.StartProviderRead(ctx, params)
	s.ErrorIs(resumedErr, rezai.ErrToolRefused)
}

func (s *ProviderReadServiceSuite) TestProviderReadsAreRecorded() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderReadServiceFixture(ctx, tdb)
	finishedAt := time.Date(2026, 6, 1, 11, 0, 0, 0, time.UTC)
	service := NewProviderReadService(tdb, test.NewClock(finishedAt))
	turn, serviceID, integrationID := f.runningTurn(ctx)

	succeeded, used, startErr := service.StartProviderRead(ctx, s.startParams(turn, serviceID, integrationID))
	s.Require().NoError(startErr)
	s.Equal(1, used)
	s.Equal(provread.StatusRunning, succeeded.Status)
	s.Equal(&turn.AgentSessionID, succeeded.AgentSessionID)
	s.Equal(&integrationID, succeeded.IntegrationID)
	record := json.RawMessage(`{"query":"{service=\"checkout-api\"}","source_url":"https://example.com/explore"}`)
	finishParams := rez.FinishProviderReadParams{ID: succeeded.ID, Read: record}
	s.Require().NoError(service.FinishProviderRead(ctx, finishParams))

	failed, used, failedStartErr := service.StartProviderRead(ctx, s.startParams(turn, serviceID, integrationID))
	s.Require().NoError(failedStartErr)
	s.Equal(2, used)
	failParams := rez.FinishProviderReadParams{ID: failed.ID, Error: "logs: 503 Service Unavailable"}
	s.Require().NoError(service.FinishProviderRead(ctx, failParams))

	storedSuccess, successErr := tdb.Client(ctx).ProviderRead.Get(ctx, succeeded.ID)
	s.Require().NoError(successErr)
	s.Equal(provread.StatusSucceeded, storedSuccess.Status)
	s.JSONEq(string(record), string(storedSuccess.Read))
	s.JSONEq(string(s.startParams(turn, serviceID, integrationID).Input), string(storedSuccess.Input))
	s.Nil(storedSuccess.Error)
	s.Require().NotNil(storedSuccess.FinishedAt)
	s.True(finishedAt.Equal(*storedSuccess.FinishedAt))

	storedFailure, failureErr := tdb.Client(ctx).ProviderRead.Get(ctx, failed.ID)
	s.Require().NoError(failureErr)
	s.Equal(provread.StatusFailed, storedFailure.Status)
	s.Require().NotNil(storedFailure.Error)
	s.Equal("logs: 503 Service Unavailable", *storedFailure.Error)
}

func (s *ProviderReadServiceSuite) TestConcurrentReadsNearTheBudgetStayWithinIt() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newProviderReadServiceFixture(ctx, tdb)
	service := NewProviderReadService(tdb, test.NewClock(time.Now()))
	turn, serviceID, integrationID := f.runningTurn(ctx)
	params := s.startParams(turn, serviceID, integrationID)
	for range rezai.MaxProviderReadsPerTurn - 2 {
		_, _, startErr := service.StartProviderRead(ctx, params)
		s.Require().NoError(startErr)
	}

	const concurrent = 6
	results := make(chan error, concurrent)
	for range concurrent {
		go func() {
			_, _, startErr := service.StartProviderRead(ctx, params)
			results <- startErr
		}()
	}
	admitted := 0
	for range concurrent {
		if startErr := <-results; startErr == nil {
			admitted++
		} else {
			s.Require().ErrorIs(startErr, rezai.ErrToolRefused)
		}
	}
	s.Equal(2, admitted, "only the reads the budget had room for are admitted")
	used, countErr := service.CountTurnProviderReads(ctx, turn.ID)
	s.Require().NoError(countErr)
	s.Equal(rezai.MaxProviderReadsPerTurn, used)
}
