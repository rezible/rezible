package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/firebase/genkit/go/ai"
	aix "github.com/firebase/genkit/go/ai/exp"
	"github.com/firebase/genkit/go/core/status"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentmessage"
	asb "github.com/rezible/rezible/ent/agentsessionbinding"
	at "github.com/rezible/rezible/ent/agentturn"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/predicate"
	provread "github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type AiAgentSessionServiceSuite struct {
	dbTestSuite
}

func TestAiAgentSessionServiceSuite(t *testing.T) {
	suite.Run(t, &AiAgentSessionServiceSuite{
		dbTestSuite: dbTestSuite{Suite: test.NewSuite()},
	})
}

type aiAgentSessionServiceFixture struct {
	s       *AiAgentSessionServiceSuite
	tdb     rez.Database
	jobs    *mocks.MockJobService
	msgs    *mocks.MockMessageQueue
	service *AiAgentSessionService
}

func (s *AiAgentSessionServiceSuite) newAiAgentSessionServiceFixture(ctx context.Context, tdb rez.Database) *aiAgentSessionServiceFixture {
	jobService := mocks.NewMockJobService(s.T())
	messageService := mocks.NewMockMessageQueue(s.T())
	messageService.EXPECT().
		Publish(mock.Anything, mock.IsType(rezai.AgentTurnUpdated{})).
		Run(func(ctx context.Context, value any) {
			event := value.(rezai.AgentTurnUpdated)
			turn, lookupErr := tdb.Client(ctx).AgentTurn.Get(ctx, event.AgentTurnId)
			s.Require().NoError(lookupErr)
			s.Equal(turn.StartedAt, event.StartedAt, "status identifies the persisted attempt")
		}).
		Return(nil).
		Maybe()
	service, serviceErr := NewAiAgentSessionService(tdb, jobService, messageService)
	s.Require().NoError(serviceErr)
	return &aiAgentSessionServiceFixture{
		s:       s,
		tdb:     tdb,
		jobs:    jobService,
		msgs:    messageService,
		service: service,
	}
}

func (f *aiAgentSessionServiceFixture) createAgentSession(ctx context.Context, input rez.AiInput) *ent.AgentSession {
	inputJson, jsonErr := json.Marshal(input)
	f.s.Require().NoError(jsonErr)

	createSession := f.tdb.Client(ctx).AgentSession.Create().
		SetAgentName("test-agent").
		SetInput(inputJson)
	session, createErr := createSession.Save(ctx)
	f.s.Require().NoError(createErr)

	return session
}

type agentTurnSeed struct {
	id           uuid.UUID
	riverJobID   int64
	input        *rez.AiAgentTurnInput
	status       at.Status
	error        error
	finishReason string
	createdAt    time.Time
	startedAt    *time.Time
	finishedAt   *time.Time
	// claimRenewedAt is when a running turn's attempt last renewed its claim; nil leaves the claim unrenewed.
	claimRenewedAt *time.Time
}

func (f *aiAgentSessionServiceFixture) createAgentTurn(ctx context.Context, session *ent.AgentSession, seed agentTurnSeed) *ent.AgentTurn {
	if seed.id == uuid.Nil {
		seed.id = uuid.New()
	}
	if seed.input == nil {
		seed.input = &rez.AiAgentTurnInput{
			Message: ai.NewUserTextMessage("test"),
		}
	}

	input, inputErr := normalizeAgentTurnInput(seed.input, true)
	f.s.Require().NoError(inputErr)

	turn, txErr := ent.WithTxReturning(ctx, f.tdb, func(ctx context.Context, client *ent.Client) (*ent.AgentTurn, error) {
		sess, sessErr := client.AgentSession.Get(ctx, session.ID)
		f.s.Require().NoError(sessErr)

		numTurns, numTurnsErr := sess.QueryTurns().Count(ctx)
		f.s.Require().NoError(numTurnsErr)
		numMsgs, numMsgsErr := sess.QueryMessages().Count(ctx)
		f.s.Require().NoError(numMsgsErr)

		createTurn := client.AgentTurn.Create().
			SetID(seed.id).
			SetAgentSessionID(session.ID).
			SetRiverJobID(seed.riverJobID).
			SetSequence(numTurns + 1).
			SetStatus(seed.status).
			SetNillableStartedAt(seed.startedAt).
			SetNillableFinishedAt(seed.finishedAt).
			SetNillableAttemptRenewedAt(seed.claimRenewedAt)
		if seed.status == at.StatusRunning {
			createTurn.SetAttemptID(uuid.New())
		}
		if !seed.createdAt.IsZero() {
			createTurn.SetCreatedAt(seed.createdAt)
		}

		if input.Resume != nil {
			createTurn.SetInputToolResume(input.Resume)
		}
		if seed.error != nil {
			createTurn.SetError(seed.error.Error())
		}
		if seed.finishReason != "" {
			createTurn.SetFinishReason(seed.finishReason)
		}
		createdTurn, createdTurnErr := createTurn.Save(ctx)
		f.s.Require().NoError(createdTurnErr)

		if inputMsg := seed.input.Message; inputMsg != nil {
			createMsg := client.AgentMessage.Create().
				SetAgentSessionID(session.ID).
				SetAgentTurnID(createdTurn.ID).
				SetSequence(numMsgs + 1).
				SetRole(agentmessage.Role(inputMsg.Role)).
				SetContent(inputMsg.Content).
				SetMetadata(inputMsg.Metadata)
			createdMsg, createdMsgErr := createMsg.Save(ctx)
			f.s.Require().NoError(createdMsgErr)

			updateCreatedTurn := createdTurn.Update().
				SetInputMessageID(createdMsg.ID)
			var updateInputMessageErr error
			createdTurn, updateInputMessageErr = updateCreatedTurn.Save(ctx)
			f.s.Require().NoError(updateInputMessageErr)

			createdTurn.Edges.Messages = append(createdTurn.Edges.Messages, createdMsg)
		}

		return createdTurn, nil
	})
	f.s.Require().NoError(txErr)

	return turn
}

func (f *aiAgentSessionServiceFixture) createAgentMessage(ctx context.Context, session *ent.AgentSession, turn *ent.AgentTurn, msg *ai.Message) *ent.AgentMessage {
	numMsgs, countErr := f.tdb.Client(ctx).AgentSession.QueryMessages(session).Count(ctx)
	f.s.Require().NoError(countErr)

	createMsg := f.tdb.Client(ctx).AgentMessage.Create().
		SetAgentSessionID(session.ID).
		SetAgentTurnID(turn.ID).
		SetSequence(numMsgs + 1).
		SetRole(agentmessage.Role(msg.Role)).
		SetContent(msg.Content).
		SetMetadata(msg.Metadata)
	createdMsg, createErr := createMsg.Save(ctx)
	f.s.Require().NoError(createErr)

	return createdMsg
}

func (s *dbTestSuite) makeAgentTurnJob(turn *ent.AgentTurn, attempt int) *river.Job[jobs.InvokeAgentTurn] {
	return &river.Job[jobs.InvokeAgentTurn]{
		JobRow: &rivertype.JobRow{
			ID:          turn.RiverJobID,
			Attempt:     attempt,
			MaxAttempts: 3,
		},
		Args: jobs.InvokeAgentTurn{
			AgentSessionID: turn.AgentSessionID,
			AgentTurnID:    turn.ID,
		},
	}
}

func (s *AiAgentSessionServiceSuite) makeJobInsertResult(id int64) *rivertype.JobInsertResult {
	return &rivertype.JobInsertResult{
		Job: &rivertype.JobRow{
			ID: id,
		},
	}
}

type testAgentInput struct {
	Foo string
}

func (i testAgentInput) Validate() error {
	return nil
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionQueuesFirstTurn() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)

	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(s.makeJobInsertResult(101), nil).
		Once()

	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input: testAgentInput{
			Foo: "bar",
		},
		Metadata: map[string]any{"baz": "123"},
	}

	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)
	s.Require().NotNil(session)
	s.Equal("test-agent", session.AgentName)
	s.Equal("123", session.Metadata["baz"])

	firstTurn, firstTurnErr := f.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(firstTurnErr)
	s.Equal(1, firstTurn.Sequence)
	s.Equal(at.StatusQueued, firstTurn.Status)
	s.Equal(int64(101), firstTurn.RiverJobID)
	s.Nil(firstTurn.InputMessageID, "the first turn takes its input from the session")
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionCreatesRequestedBindings() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	resourceRef := uuid.NewString()

	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(s.makeJobInsertResult(101), nil).
		Once()

	bindingRef := rez.ProviderResourceRef{
		Provider:    "rezible",
		ResourceRef: resourceRef,
	}
	bindingParams := rez.AiAgentSessionBindingParams{
		ProviderResourceRef: bindingRef,
		Metadata:            map[string]any{"origin": "test"},
	}
	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input: testAgentInput{
			Foo: "bar",
		},
		Bindings: []rez.AiAgentSessionBindingParams{bindingParams},
	}

	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)
	s.Require().NotNil(session)

	bindingPreds := []predicate.AgentSessionBinding{
		asb.Provider(bindingParams.Provider),
		asb.ProviderNamespace(bindingParams.ProviderNamespace),
		asb.ProviderResourceRef(resourceRef),
	}
	binding, bindingErr := f.service.LookupAgentSessionBinding(ctx, bindingPreds...)
	s.Require().NoError(bindingErr)
	s.Equal(session.ID, binding.AgentSessionID)
	s.Nil(binding.IntegrationID)
	s.Equal("test", binding.Metadata["origin"])
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionRejectsExternalBindingWithoutNamespace() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input: testAgentInput{
			Foo: "bar",
		},
		Bindings: []rez.AiAgentSessionBindingParams{{
			ProviderResourceRef: rez.ProviderResourceRef{
				Provider:    "slack",
				ResourceRef: "thread:C123:123.456",
			},
		}},
	}

	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Nil(session)
	s.ErrorIs(createErr, errs.ErrInvalidInput)
	agentSessionCount, agentSessionCountErr := f.tdb.Client(ctx).AgentSession.Query().Count(ctx)
	s.Require().NoError(agentSessionCountErr)

	s.Zero(agentSessionCount)
	agentSessionBindingCount, agentSessionBindingCountErr := f.tdb.Client(ctx).AgentSessionBinding.Query().Count(ctx)
	s.Require().NoError(agentSessionBindingCountErr)

	s.Zero(agentSessionBindingCount)
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionRejectsIntegrationProviderMismatchAtomically() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	intg := f.s.createTestIntegration(ctx, f.tdb, "org-1")

	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input: testAgentInput{
			Foo: "bar",
		},
		Bindings: []rez.AiAgentSessionBindingParams{{
			ProviderResourceRef: rez.ProviderResourceRef{
				Provider:          "slack",
				ProviderNamespace: "T123",
				ResourceRef:       "thread:C123:123.456",
			},
			IntegrationID: &intg.ID,
		}},
	}

	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Nil(session)
	s.ErrorIs(createErr, errs.ErrInvalidInput)
	agentSessionCount, agentSessionCountErr := f.tdb.Client(ctx).AgentSession.Query().Count(ctx)
	s.Require().NoError(agentSessionCountErr)

	s.Zero(agentSessionCount)
	agentSessionBindingCount, agentSessionBindingCountErr := f.tdb.Client(ctx).AgentSessionBinding.Query().Count(ctx)
	s.Require().NoError(agentSessionBindingCountErr)

	s.Zero(agentSessionBindingCount)
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionRollsBackWhenJobInsertFails() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	client := f.tdb.Client(ctx)

	insertJobErr := errors.New("job insert failed")
	f.jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(nil, insertJobErr).
		Once()

	sessionsBefore, countSessBeforeErr := client.AgentSession.Query().Count(ctx)
	s.Require().NoError(countSessBeforeErr)

	turnsBefore, countTurnsBeforeErr := client.AgentTurn.Query().Count(ctx)
	s.Require().NoError(countTurnsBeforeErr)

	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input: testAgentInput{
			Foo: "bar",
		},
	}
	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Nil(session)
	s.ErrorIs(createErr, insertJobErr)

	sessionsAfter, countSessAfterErr := client.AgentSession.Query().Count(ctx)
	s.Require().NoError(countSessAfterErr)

	turnsAfter, countTurnsErr := client.AgentTurn.Query().Count(ctx)
	s.Require().NoError(countTurnsErr)

	s.Equal(sessionsBefore, sessionsAfter)
	s.Equal(turnsBefore, turnsAfter)
}

func (s *AiAgentSessionServiceSuite) TestRequestAgentTurnValidatesInputAndCompletedRoot() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	session := f.createAgentSession(ctx, testAgentInput{
		Foo: "bar",
	})

	initialTurn := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID: 201,
		status:     at.StatusQueued,
	})

	validParams := &rez.RequestAiAgentTurnParams{
		Input: &rez.AiAgentTurnInput{
			Message: ai.NewUserTextMessage("follow up"),
		},
	}

	turn, requestErr := f.service.RequestAgentTurn(ctx, session.ID, validParams)
	s.Nil(turn)
	s.ErrorIs(requestErr, errs.ErrConflict)
	s.ErrorIs(requestErr, errs.ErrAgentSessionBusy, "an active turn is temporary")

	setInitialCompleted := f.tdb.Client(ctx).AgentTurn.UpdateOneID(initialTurn.ID).
		SetStatus(at.StatusCompleted).
		SetFinishReason(string(aix.AgentFinishReasonStop)).
		SetFinishedAt(time.Now().UTC())
	s.Require().NoError(setInitialCompleted.Exec(ctx))

	turn, requestErr = f.service.RequestAgentTurn(ctx, session.ID, nil)
	s.Nil(turn)
	s.ErrorIs(requestErr, errs.ErrInvalidInput)

	emptyParams := &rez.RequestAiAgentTurnParams{
		Input: &rez.AiAgentTurnInput{
			Resume: &aix.ToolResume{},
		},
	}
	turn, requestErr = f.service.RequestAgentTurn(ctx, session.ID, emptyParams)
	s.Nil(turn)
	s.ErrorIs(requestErr, errs.ErrInvalidInput)

	f.jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, (*river.InsertOpts)(nil)).
		Return(s.makeJobInsertResult(202), nil).
		Once()

	turn, requestErr = f.service.RequestAgentTurn(ctx, session.ID, validParams)
	s.Require().NoError(requestErr)
	s.Require().NotNil(turn)
	s.Equal(at.StatusQueued, turn.Status)
	s.Equal(2, turn.Sequence)
	s.Equal(int64(202), turn.RiverJobID)
	s.Equal(initialTurn.AgentSessionID, turn.AgentSessionID)
	s.Require().NotNil(turn.InputMessageID)

	inputMsg, inputMsgErr := f.tdb.Client(ctx).AgentTurn.QueryInputMessage(turn).Only(ctx)
	s.Require().NoError(inputMsgErr)
	s.Equal(agentmessage.RoleUser, inputMsg.Role)
	s.Equal("follow up", rezai.GenkitMessage(inputMsg).Text())
}

func (f *aiAgentSessionServiceFixture) requestBoundTurn(ctx context.Context, sessionID uuid.UUID, ref rez.ProviderResourceRef) (*ent.AgentTurn, error) {
	params := &rez.RequestAiAgentTurnParams{
		Input:               &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("replayed")},
		ProviderResourceRef: &ref,
	}
	return f.service.RequestAgentTurn(ctx, sessionID, params)
}

func (f *aiAgentSessionServiceFixture) countSessionTurns(ctx context.Context, sessionID uuid.UUID) int {
	queryTurns := f.tdb.Client(ctx).AgentTurn.Query().
		Where(at.AgentSessionID(sessionID))
	count, countErr := queryTurns.Count(ctx)
	f.s.Require().NoError(countErr)
	return count
}

func (f *aiAgentSessionServiceFixture) turnInputText(ctx context.Context, turn *ent.AgentTurn) string {
	inputMessage, inputErr := f.tdb.Client(ctx).AgentTurn.QueryInputMessage(turn).Only(ctx)
	f.s.Require().NoError(inputErr)
	return rezai.GenkitMessage(inputMessage).Text()
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionBindsFirstTurn() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(s.makeJobInsertResult(401), nil).
		Once()

	threadRef := rez.ProviderResourceRef{Provider: "rezible", ResourceRef: uuid.NewString()}
	messageRef := rez.ProviderResourceRef{Provider: "rezible", ResourceRef: uuid.NewString()}
	params := rez.CreateAiAgentSessionParams{
		AgentName:          "test-agent",
		Input:              testAgentInput{Foo: "bar"},
		Bindings:           []rez.AiAgentSessionBindingParams{{ProviderResourceRef: threadRef}},
		InitialTurnBinding: &rez.AiAgentSessionBindingParams{ProviderResourceRef: messageRef},
	}
	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)

	firstTurn, firstTurnErr := f.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(firstTurnErr)
	firstBinding, firstBindingErr := f.service.LookupAgentSessionBinding(ctx, asb.ProviderResourceRef(messageRef.ResourceRef))
	s.Require().NoError(firstBindingErr)
	s.Equal(session.ID, firstBinding.AgentSessionID)
	s.Require().NotNil(firstBinding.AgentTurnID)
	s.Equal(firstTurn.ID, *firstBinding.AgentTurnID)

	threadPreds := []predicate.AgentSessionBinding{
		asb.AgentSessionID(session.ID),
		asb.AgentTurnIDIsNil(),
	}
	threadBinding, threadErr := f.service.LookupAgentSessionBinding(ctx, threadPreds...)
	s.Require().NoError(threadErr, "the session binding is found beside the turn binding")
	s.Equal(threadRef.ResourceRef, threadBinding.ProviderResourceRef)

	replayed, replayErr := f.requestBoundTurn(ctx, session.ID, messageRef)
	s.Require().NoError(replayErr)
	s.Equal(firstTurn.ID, replayed.ID, "a replay of the starting message returns the first turn")
	s.Nil(replayed.InputMessageID, "a replay does not give the first turn its input")
	s.Equal(1, f.countSessionTurns(ctx, session.ID))

	threadTurn, threadTurnErr := f.requestBoundTurn(ctx, session.ID, threadRef)
	s.Nil(threadTurn)
	s.ErrorIs(threadTurnErr, errs.ErrConflict, "a turn cannot take the session's own binding")
	s.NotErrorIs(threadTurnErr, errs.ErrAgentSessionBusy)
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionConflictKeepsCallerTransaction() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(s.makeJobInsertResult(441), nil).
		Times(2)

	messageRef := rez.ProviderResourceRef{Provider: "rezible", ResourceRef: uuid.NewString()}
	params := rez.CreateAiAgentSessionParams{
		AgentName:          "test-agent",
		Input:              testAgentInput{Foo: "bar"},
		InitialTurnBinding: &rez.AiAgentSessionBindingParams{ProviderResourceRef: messageRef},
	}
	_, createErr := f.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)

	txErr := f.tdb.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		duplicate, duplicateErr := f.service.CreateAgentSession(ctx, params)
		s.Nil(duplicate)
		s.ErrorIs(duplicateErr, errs.ErrConflict, "a duplicate start is a conflict")
		_, queryErr := tx.AgentSession.Query().Count(ctx)
		s.Require().NoError(queryErr, "the caller's transaction is still usable after the conflict")
		return nil
	})
	s.Require().NoError(txErr)
}

func (s *AiAgentSessionServiceSuite) TestWorkerFailsFirstTurnWhoseInputCannotBeMade() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	catalogue := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, catalogue, nil)
	s.Require().NoError(workerErr)
	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(s.makeJobInsertResult(461), nil).
		Once()

	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input:     testAgentInput{Foo: "bar"},
	}
	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)
	firstTurn, firstTurnErr := f.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(firstTurnErr)

	catalogue.EXPECT().
		MakeInitialTurnInput(mock.Anything, mock.Anything).
		Return(nil, errors.New("agent not found")).
		Once()

	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(firstTurn, 1)))

	failed, failedErr := f.service.GetAgentTurn(ctx, firstTurn.ID)
	s.Require().NoError(failedErr)
	s.Equal(at.StatusFailed, failed.Status, "the first attempt fails the turn")
	s.Require().NotNil(failed.Error)
	s.Contains(*failed.Error, "agent not found")
	s.Nil(failed.InputMessageID)
}

func (s *AiAgentSessionServiceSuite) TestWorkerSavesSessionInputForFirstTurn() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	catalogue := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, catalogue, nil)
	s.Require().NoError(workerErr)
	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(s.makeJobInsertResult(451), nil).
		Once()

	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input:     testAgentInput{Foo: "bar"},
	}
	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)
	firstTurn, firstTurnErr := f.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(firstTurnErr)

	catalogue.EXPECT().
		MakeInitialTurnInput(mock.Anything, mock.Anything).
		Run(func(_ context.Context, sess *ent.AgentSession) {
			s.Equal(session.ID, sess.ID)
		}).
		Return(&rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("prepared")}, nil).
		Once()
	reply := ai.NewModelTextMessage("done")
	catalogue.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			s.Equal(firstTurn.ID, params.Turn.ID)
			s.Require().NotNil(params.Input)
			s.Require().NotNil(params.Input.Message)
			s.Equal("prepared", params.Input.Message.Text(), "the first turn is invoked with the session's input")
			s.False(params.ContinueFromState)
		}).
		Return(&rez.AiAgentInvocationResult{
			State:        rez.AiAgentTurnState{Messages: []*ai.Message{ai.NewUserTextMessage("prepared"), reply}},
			Response:     reply,
			FinishReason: aix.AgentFinishReasonStop,
		}, nil).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()

	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(firstTurn, 1)))

	saved, savedErr := f.service.GetAgentTurn(ctx, firstTurn.ID)
	s.Require().NoError(savedErr)
	s.Equal(at.StatusCompleted, saved.Status)
	s.Require().NotNil(saved.InputMessageID, "the session's input is saved as the turn's input message")
	s.Equal("prepared", f.turnInputText(ctx, saved))
}

func (s *AiAgentSessionServiceSuite) TestRequestAgentTurnBindsProviderResource() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	session := f.createAgentSession(ctx, testAgentInput{Foo: "bar"})
	otherSession := f.createAgentSession(ctx, testAgentInput{Foo: "baz"})
	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(s.makeJobInsertResult(421), nil).
		Times(2)

	messageRef := rez.ProviderResourceRef{Provider: "rezible", ResourceRef: "message:" + uuid.NewString()}
	bound, boundErr := f.requestBoundTurn(ctx, session.ID, messageRef)
	s.Require().NoError(boundErr)
	repeated, repeatErr := f.requestBoundTurn(ctx, session.ID, messageRef)
	s.Require().NoError(repeatErr)
	s.Equal(bound.ID, repeated.ID, "a repeat in the session returns the one turn")
	s.Equal(1, f.countSessionTurns(ctx, session.ID))

	otherTurn, otherErr := f.requestBoundTurn(ctx, otherSession.ID, messageRef)
	s.Nil(otherTurn)
	s.ErrorIs(otherErr, errs.ErrConflict, "another session cannot take a bound resource")
	s.NotErrorIs(otherErr, errs.ErrAgentSessionBusy)
	s.NotContains(otherErr.Error(), session.ID.String())
	s.Zero(f.countSessionTurns(ctx, otherSession.ID))

	otherTenantCtx, _ := s.SetupTestDatabase()
	foreignTurn, foreignErr := f.requestBoundTurn(otherTenantCtx, session.ID, messageRef)
	s.Nil(foreignTurn)
	s.True(ent.IsNotFound(foreignErr), "another tenant cannot request in the session: %v", foreignErr)

	otherTenantSession := f.createAgentSession(otherTenantCtx, testAgentInput{Foo: "qux"})
	tenantTurn, tenantErr := f.requestBoundTurn(otherTenantCtx, otherTenantSession.ID, messageRef)
	s.Require().NoError(tenantErr, "resource bindings are unique within a tenant")
	s.NotEqual(bound.ID, tenantTurn.ID)
}

func (s *AiAgentSessionServiceSuite) TestWorkerPersistsSuccessfulResultAndPublishesEvent() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := f.createAgentSession(ctx, testAgentInput{
		Foo: "bar",
	})

	initialTurn := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID:   501,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	s.Require().NotNil(initialTurn)
	initialReply := ai.NewModelTextMessage("ready")
	f.createAgentMessage(ctx, session, initialTurn, initialReply)

	followUpInput := ai.NewUserTextMessage("baz")
	followUp := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID: 502,
		status:     at.StatusQueued,
		input: &rez.AiAgentTurnInput{
			Message: followUpInput,
		},
	})
	s.Require().NotNil(followUp)

	followUpReply := ai.NewModelTextMessage("done")
	artifact := &aix.Artifact{
		Name:     "report",
		Parts:    []*ai.Part{ai.NewTextPart("new report")},
		Metadata: map[string]any{"version": "new"},
	}
	createAgentArtifact := f.tdb.Client(ctx).AgentArtifact.Create().
		SetAgentSessionID(session.ID).
		SetAgentTurnID(initialTurn.ID).
		SetName(artifact.Name).
		SetParts([]*ai.Part{ai.NewTextPart("old report")}).
		SetMetadata(map[string]any{"version": "old"})

	execAgentArtifactErr := createAgentArtifact.Exec(ctx)
	s.Require().NoError(execAgentArtifactErr)

	turnResult := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: []*ai.Message{
				rezai.GenkitMessage(initialTurn.Edges.Messages[0]),
				initialReply,
				followUpInput,
				followUpReply,
			},
			Artifacts: []*aix.Artifact{artifact},
		},
		Response:     followUpReply,
		FinishReason: aix.AgentFinishReasonStop,
	}

	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			s.Equal(session.ID, params.Session.ID, "invocation session")
			s.Equal(followUp.ID, params.Turn.ID, "invocation turn")
			s.Require().NotNil(params.Input)
			s.Require().NotNil(params.Input.Message)
			s.Equal("baz", params.Input.Message.Text(), "follow-up input")
			s.Require().Len(params.State.Messages, 2)
			s.Equal("test", params.State.Messages[0].Text(), "initial input history")
			s.Equal("ready", params.State.Messages[1].Text(), "initial reply history")
		}).
		Return(turnResult, nil).
		Once()

	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Run(func(_ context.Context, value any) {
			event := value.(*rezai.EventOnAgentTurnFinished)
			s.Equal(session.ID, event.AgentSessionId, "published session")
			s.Equal(followUp.ID, event.AgentTurnId, "published turn")
			s.Equal(aix.AgentFinishReasonStop, event.FinishReason)
			s.Equal(followUpReply, event.Response)
		}).
		Return(nil).
		Once()

	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(followUp, 1)))

	queryTurn := f.tdb.Client(ctx).AgentTurn.Query().
		Where(at.ID(followUp.ID)).
		WithMessages().
		WithArtifacts()
	turn, queryTurnErr := queryTurn.Only(ctx)
	s.Require().NoError(queryTurnErr)
	s.Equal(at.StatusCompleted, turn.Status)
	s.Nil(turn.Error)
	s.Equal(string(aix.AgentFinishReasonStop), turn.FinishReason)
	s.NotNil(turn.FinishedAt)

	queryTurnMessages := f.tdb.Client(ctx).AgentTurn.QueryMessages(turn).Order(agentmessage.BySequence())
	turnMsgs, queryMsgsErr := queryTurnMessages.All(ctx)
	s.Require().NoError(queryMsgsErr)
	s.Require().Len(turnMsgs, 2)
	s.Equal("baz", rezai.GenkitMessage(turnMsgs[0]).Text())
	s.Equal("done", rezai.GenkitMessage(turnMsgs[1]).Text())
	s.Equal(3, turnMsgs[0].Sequence)
	s.Equal(4, turnMsgs[1].Sequence)

	updatedArtifact, artifactErr := f.tdb.Client(ctx).AgentSession.QueryArtifacts(session).Only(ctx)
	s.Require().NoError(artifactErr)
	s.Equal(followUp.ID, *updatedArtifact.LastAgentTurnID)
	s.Equal("new", updatedArtifact.Metadata["version"])
	s.Require().Len(updatedArtifact.Parts, 1)
	s.Equal("new report", updatedArtifact.Parts[0].Text)
}

func (s *AiAgentSessionServiceSuite) TestWorkerFailsTurnWhenAgentReturnsNilResult() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := f.createAgentSession(ctx, testAgentInput{})

	_ = f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID:   551,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	turn := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID: 552,
		status:     at.StatusQueued,
	})

	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(nil, nil).
		Times(3)

	for attempt := 1; attempt <= 3; attempt++ {
		workErr := worker.Work(ctx, s.makeAgentTurnJob(turn, attempt))
		s.Require().ErrorContains(workErr, "agent returned no result")
		persisted, persistedErr := f.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
		s.Require().NoError(persistedErr)
		if attempt < 3 {
			s.Equal(at.StatusQueued, persisted.Status)
			s.Nil(persisted.FinishedAt)
		}
	}

	turn, turnErr := f.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
	s.Require().NoError(turnErr)
	s.Equal(at.StatusFailed, turn.Status)
	s.Require().NotNil(turn.Error)
	s.Contains(*turn.Error, "agent returned no result")
	s.Equal(string(aix.AgentFinishReasonFailed), turn.FinishReason)
	s.NotNil(turn.FinishedAt)
}

func (s *AiAgentSessionServiceSuite) TestWorkerRecordsTurnSpan() {
	spans := tracetest.NewSpanRecorder()
	previousProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	s.T().Cleanup(func() { otel.SetTracerProvider(previousProvider) })

	metrics := test.RecordMetrics(s.T())

	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	// A session has one active turn, so each outcome has its own session.
	queueTurn := func(riverJobID int64) (*ent.AgentSession, *ent.AgentTurn) {
		session := f.createAgentSession(ctx, testAgentInput{})
		_ = f.createAgentTurn(ctx, session, agentTurnSeed{
			riverJobID:   riverJobID,
			status:       at.StatusCompleted,
			finishReason: string(aix.AgentFinishReasonStop),
		})
		return session, f.createAgentTurn(ctx, session, agentTurnSeed{
			riverJobID: riverJobID + 1,
			status:     at.StatusQueued,
		})
	}
	session, completed := queueTurn(561)
	_, failed := queueTurn(571)

	reply := ai.NewModelTextMessage("done")
	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.MatchedBy(func(params rez.InvokeAiAgentTurnParams) bool {
			return params.Turn.ID == completed.ID
		})).
		Run(s.reportTurnUsage("test/span-model", 100, 60, 20, 2)).
		Return(&rez.AiAgentInvocationResult{Response: reply, FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(completed, 1)))

	modelErr := errors.New("model unavailable")
	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.MatchedBy(func(params rez.InvokeAiAgentTurnParams) bool {
			return params.Turn.ID == failed.ID
		})).
		Return(nil, modelErr).
		Once()
	s.Require().ErrorIs(worker.Work(ctx, s.makeAgentTurnJob(failed, 3)), modelErr)

	turnSpans := make(map[string]sdktrace.ReadOnlySpan)
	for _, span := range spans.Ended() {
		if span.Name() != "agent.turn" {
			continue
		}
		for _, attr := range span.Attributes() {
			if attr.Key == "agent_turn_id" {
				turnSpans[attr.Value.AsString()] = span
			}
		}
	}
	s.Require().Len(turnSpans, 2)

	completedSpan := turnSpans[completed.ID.String()]
	s.Require().NotNil(completedSpan)
	s.Subset(completedSpan.Attributes(), []attribute.KeyValue{
		attribute.String("agent", "test-agent"),
		attribute.String("agent_session_id", session.ID.String()),
		attribute.String("outcome", "completed"),
		attribute.String("finish_reason", string(aix.AgentFinishReasonStop)),
		attribute.String("model", "test/span-model"),
		attribute.Int("input_tokens", 100),
		attribute.Int("cached_input_tokens", 60),
		attribute.Int("output_tokens", 20),
		attribute.Int("model_calls", 1),
		attribute.Int("peak_input_tokens", 100),
		attribute.Int("read_count", 2),
	})
	s.Equal(codes.Unset, completedSpan.Status().Code)

	failedSpan := turnSpans[failed.ID.String()]
	s.Require().NotNil(failedSpan)
	s.Subset(failedSpan.Attributes(), []attribute.KeyValue{
		attribute.String("outcome", "failed"),
		attribute.String("finish_reason", string(aix.AgentFinishReasonFailed)),
		attribute.String("model", "none"),
		attribute.Int("input_tokens", 0),
		attribute.Int("read_count", 0),
	})
	s.Equal(codes.Error, failedSpan.Status().Code)
	s.Contains(failedSpan.Status().Description, "model unavailable")
	s.Require().NotEmpty(failedSpan.Events())
	s.Equal("exception", failedSpan.Events()[0].Name)

	agent := attribute.String("agent", "test-agent")
	model := attribute.String("model", "test/span-model")
	s.EqualValues(1, metrics.Count("rezible.backend.agent.turn.duration", agent, model, attribute.String("outcome", "completed")))
	s.EqualValues(1, metrics.Count("rezible.backend.agent.turn.duration", agent, attribute.String("model", "none"), attribute.String("outcome", "failed")))
	s.EqualValues(2, metrics.Count("rezible.backend.agent.turn.duration", agent))
	s.EqualValues(100, metrics.Count("rezible.backend.agent.turn.tokens", agent, model, attribute.String("token_type", "input")))
	s.EqualValues(60, metrics.Count("rezible.backend.agent.turn.tokens", agent, model, attribute.String("token_type", "cached_input")))
	s.EqualValues(20, metrics.Count("rezible.backend.agent.turn.tokens", agent, model, attribute.String("token_type", "output")))
	s.EqualValues(2, metrics.Count("rezible.backend.agent.turn.reads", agent))
}

// reportTurnUsage is an invocation that reports what it used to the attempt's tally.
func (s *AiAgentSessionServiceSuite) reportTurnUsage(model string, inputTokens, cachedInputTokens, outputTokens, reads int) func(context.Context, rez.InvokeAiAgentTurnParams) {
	return func(ctx context.Context, _ rez.InvokeAiAgentTurnParams) {
		rezai.AddModelUsage(ctx, model, inputTokens, cachedInputTokens, outputTokens)
		for range reads {
			rezai.AddRead(ctx)
		}
	}
}

func (f *aiAgentSessionServiceFixture) requireTurnUsage(ctx context.Context, turnID uuid.UUID, model string, inputTokens, cachedInputTokens, outputTokens int) {
	turn, turnErr := f.tdb.Client(ctx).AgentTurn.Get(ctx, turnID)
	f.s.Require().NoError(turnErr)
	f.s.Equal(model, turn.Model, "model")
	f.s.Equal(inputTokens, turn.InputTokens, "input tokens")
	f.s.Equal(cachedInputTokens, turn.CachedInputTokens, "cached input tokens")
	f.s.Equal(outputTokens, turn.OutputTokens, "output tokens")
}

func (s *AiAgentSessionServiceSuite) TestWorkerAddsUsageAcrossAttempts() {
	ctx, tdb := s.SetupTestDatabase()
	sessionFixture := s.newAiAgentSessionServiceFixture(ctx, tdb)
	failedTurn := sessionFixture.newFailedTurnFixture(ctx, 1001)

	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(s.reportTurnUsage("test/first", 100, 60, 10, 0)).
		Return(nil, errors.New("model unavailable")).
		Once()
	s.Require().Error(failedTurn.worker.Work(ctx, s.makeAgentTurnJob(failedTurn.turn, 1)))
	sessionFixture.requireTurnUsage(ctx, failedTurn.turn.ID, "test/first", 100, 60, 10)

	reply := ai.NewModelTextMessage("done")
	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(s.reportTurnUsage("test/second", 200, 120, 20, 0)).
		Return(&rez.AiAgentInvocationResult{Response: reply, FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	sessionFixture.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(failedTurn.worker.Work(ctx, s.makeAgentTurnJob(failedTurn.turn, 2)))
	sessionFixture.requireTurnUsage(ctx, failedTurn.turn.ID, "test/second", 300, 180, 30)
}

func (s *AiAgentSessionServiceSuite) TestRetriedTurnKeepsEarlierUsage() {
	ctx, tdb := s.SetupTestDatabase()
	sessionFixture := s.newAiAgentSessionServiceFixture(ctx, tdb)
	failedTurn := sessionFixture.newFailedTurnFixture(ctx, 1011)

	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(s.reportTurnUsage("test/model", 100, 60, 10, 0)).
		Return(nil, errors.New("model unavailable")).
		Once()
	s.Require().Error(failedTurn.worker.Work(ctx, s.makeAgentTurnJob(failedTurn.turn, 3)))

	sessionFixture.jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(s.makeJobInsertResult(1013), nil).
		Once()
	retried, retryErr := sessionFixture.service.RetryAgentTurn(ctx, failedTurn.turn.ID)
	s.Require().NoError(retryErr)
	s.Equal(100, retried.InputTokens, "a retry keeps what the turn has cost")
	s.Equal(60, retried.CachedInputTokens)

	reply := ai.NewModelTextMessage("done")
	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(ctx context.Context, _ rez.InvokeAiAgentTurnParams) {
			rezai.AddModelUsage(ctx, "test/model", 50, 30, 5)
		}).
		Return(&rez.AiAgentInvocationResult{Response: reply, FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	sessionFixture.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(failedTurn.worker.Work(ctx, s.makeAgentTurnJob(retried, 1)))
	sessionFixture.requireTurnUsage(ctx, failedTurn.turn.ID, "test/model", 150, 90, 15)
	finished, finishedErr := sessionFixture.tdb.Client(ctx).AgentTurn.Get(ctx, failedTurn.turn.ID)
	s.Require().NoError(finishedErr)
	s.Equal(2, finished.ModelCalls, "model calls add across attempts")
	s.Equal(100, finished.PeakInputTokens, "the peak is the largest call of any attempt")
}

func (s *AiAgentSessionServiceSuite) TestTurnAbortedDuringAttemptKeepsItsUsage() {
	ctx, tdb := s.SetupTestDatabase()
	sessionFixture := s.newAiAgentSessionServiceFixture(ctx, tdb)
	failedTurn := sessionFixture.newFailedTurnFixture(ctx, 1021)

	sessionFixture.jobs.EXPECT().
		Cancel(mock.Anything, failedTurn.turn.RiverJobID).
		Return(nil).
		Once()
	reply := ai.NewModelTextMessage("done")
	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(ctx context.Context, params rez.InvokeAiAgentTurnParams) {
			s.reportTurnUsage("test/model", 100, 60, 10, 1)(ctx, params)
			_, abortErr := sessionFixture.service.AbortAgentTurn(ctx, failedTurn.turn.ID)
			s.Require().NoError(abortErr)
		}).
		Return(&rez.AiAgentInvocationResult{Response: reply, FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()

	workErr := failedTurn.worker.Work(ctx, s.makeAgentTurnJob(failedTurn.turn, 1))
	s.Require().ErrorIs(workErr, &river.JobCancelError{})

	aborted, abortedErr := sessionFixture.tdb.Client(ctx).AgentTurn.Get(ctx, failedTurn.turn.ID)
	s.Require().NoError(abortedErr)
	s.Equal(at.StatusAborted, aborted.Status)
	sessionFixture.requireTurnUsage(ctx, failedTurn.turn.ID, "test/model", 100, 60, 10)
}

func (s *AiAgentSessionServiceSuite) TestDuplicateDeliveryWaitsForTheRunningAttempt() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := f.createAgentSession(ctx, testAgentInput{})

	_ = f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID:   601,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})

	turn := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID:     602,
		status:         at.StatusRunning,
		startedAt:      new(time.Now().UTC().Add(-time.Minute)),
		claimRenewedAt: new(time.Now().UTC()),
	})
	claimed := turn.AttemptID

	// Even the job's last attempt waits rather than failing a turn another worker is running.
	workErr := worker.Work(ctx, s.makeAgentTurnJob(turn, 3))
	s.Require().ErrorIs(workErr, &river.JobSnoozeError{})

	var turnErr error
	turn, turnErr = f.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
	s.Require().NoError(turnErr)
	s.Equal(at.StatusRunning, turn.Status)
	s.Equal(claimed, turn.AttemptID, "the running attempt keeps its claim")
	s.Nil(turn.Error)
	s.Nil(turn.FinishedAt)
	s.Empty(runtime.Calls)
	s.Empty(f.msgs.Calls)
}

func (s *AiAgentSessionServiceSuite) TestAbortAgentTurnIsIdempotent() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	session := f.createAgentSession(ctx, testAgentInput{})
	turn := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID: 701,
		status:     at.StatusQueued,
	})

	f.jobs.EXPECT().
		Cancel(mock.Anything, int64(701)).
		Return(nil).
		Once()

	aborted, abortErr := f.service.AbortAgentTurn(ctx, turn.ID)
	s.Require().NoError(abortErr)
	s.Equal(at.StatusAborted, aborted.Status)
	s.Equal(string(aix.AgentFinishReasonAborted), aborted.FinishReason)
	s.Nil(aborted.Error)
	s.NotNil(aborted.FinishedAt)

	abortedAgain, abortAgainErr := f.service.AbortAgentTurn(ctx, turn.ID)
	s.Require().NoError(abortAgainErr)
	s.Equal(aborted.ID, abortedAgain.ID)
	s.Equal(at.StatusAborted, abortedAgain.Status)
}

func (s *AiAgentSessionServiceSuite) TestRetryAgentTurnRefusesALearningExtractionTurn() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	session := f.createAgentSession(ctx, testAgentInput{})
	f.tdb.Client(ctx).AgentSession.UpdateOne(session).SetAgentName(rezai.LearningExtractorAgentName).ExecX(ctx)
	failed := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID:   811,
		status:       at.StatusFailed,
		error:        fmt.Errorf("failed"),
		finishReason: string(aix.AgentFinishReasonFailed),
	})

	_, retryErr := f.service.RetryAgentTurn(ctx, failed.ID)
	s.Require().ErrorIs(retryErr, errs.ErrConflict, "an extraction run decides once for its evidence")
}

func (s *AiAgentSessionServiceSuite) TestRetryAgentTurnRequeuesSameTurnAndClearsTerminalState() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	session := f.createAgentSession(ctx, testAgentInput{})

	root := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID:   801,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	s.Require().NotNil(root)

	inputMsg := ai.NewUserTextMessage("retry me")

	turn := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID: 802,
		input: &rez.AiAgentTurnInput{
			Message: inputMsg,
		},
		status:       at.StatusFailed,
		error:        fmt.Errorf("failed"),
		finishReason: string(aix.AgentFinishReasonFailed),
		startedAt:    new(time.Now().UTC().Add(-2 * time.Minute)),
		finishedAt:   new(time.Now().UTC().Add(-time.Minute)),
	})

	args := jobs.InvokeAgentTurn{
		AgentTurnID:    turn.ID,
		AgentSessionID: session.ID,
	}
	f.jobs.EXPECT().
		Insert(mock.Anything, args, mock.Anything).
		Return(s.makeJobInsertResult(803), nil).
		Once()

	msgsBefore, msgsBeforeErr := f.tdb.Client(ctx).AgentTurn.QueryMessages(turn).Count(ctx)
	s.Require().NoError(msgsBeforeErr)

	retried, retryErr := f.service.RetryAgentTurn(ctx, turn.ID)
	s.Require().NoError(retryErr)
	s.Equal(turn.ID, retried.ID)
	s.Equal(at.StatusQueued, retried.Status)
	s.Equal(int64(803), retried.RiverJobID)
	s.Nil(retried.Error)
	s.Nil(retried.StartedAt)
	s.Nil(retried.FinishedAt)
	s.Empty(retried.FinishReason)

	msgsAfter, msgsAfterErr := f.tdb.Client(ctx).AgentTurn.QueryMessages(retried).Count(ctx)
	s.Require().NoError(msgsAfterErr)
	s.Require().Equal(msgsBefore, msgsAfter)
}

// failedTurnFixture is a session with one completed turn and a queued turn whose input asks for a check.
type failedTurnFixture struct {
	worker   *InvokeAgentTurnWorker
	runtime  *mocks.MockAiAgentCatalogue
	session  *ent.AgentSession
	history  []*ai.Message
	turn     *ent.AgentTurn
	input    *ai.Message
	toolCall *ai.Message
	toolResp *ai.Message
}

func (f *aiAgentSessionServiceFixture) newFailedTurnFixture(ctx context.Context, jobID int64) *failedTurnFixture {
	runtime := mocks.NewMockAiAgentCatalogue(f.s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	f.s.Require().NoError(workerErr)
	session := f.createAgentSession(ctx, testAgentInput{})
	root := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID:   jobID,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	rootReply := ai.NewModelTextMessage("ready")
	f.createAgentMessage(ctx, session, root, rootReply)

	input := ai.NewUserTextMessage("check the service")
	turn := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID: jobID + 1,
		status:     at.StatusQueued,
		input:      &rez.AiAgentTurnInput{Message: input},
	})
	call := &ai.ToolRequest{Name: "check_service", Ref: "check-1", Input: map[string]any{}}
	response := &ai.ToolResponse{Name: "check_service", Ref: "check-1", Output: "healthy"}
	return &failedTurnFixture{
		worker:   worker,
		runtime:  runtime,
		session:  session,
		history:  []*ai.Message{rezai.GenkitMessage(root.Edges.Messages[0]), rootReply},
		turn:     turn,
		input:    input,
		toolCall: ai.NewModelMessage(ai.NewToolRequestPart(call)),
		toolResp: ai.NewMessage(ai.RoleTool, nil, ai.NewToolResponsePart(response)),
	}
}

// failAfterTool expects one invocation that starts from the turn's input, commits a tool call and its response,
// then fails with a model error.
func (f *failedTurnFixture) failAfterTool(s *AiAgentSessionServiceSuite) {
	failed := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: append(append([]*ai.Message{}, f.history...), f.input, f.toolCall, f.toolResp),
		},
		FinishReason: aix.AgentFinishReasonFailed,
		Error:        errors.New("model unavailable"),
	}
	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			s.Require().Len(params.State.Messages, 2)
		}).
		Return(failed, nil).
		Once()
}

func (f *aiAgentSessionServiceFixture) turnMessageTexts(ctx context.Context, turn *ent.AgentTurn) []string {
	queryMessages := f.tdb.Client(ctx).AgentTurn.QueryMessages(turn).Order(agentmessage.BySequence())
	msgs, queryErr := queryMessages.All(ctx)
	f.s.Require().NoError(queryErr)
	texts := make([]string, len(msgs))
	for i, m := range msgs {
		msg := rezai.GenkitMessage(m)
		texts[i] = string(msg.Role) + ":" + msg.Text()
		for _, part := range msg.Content {
			if part.ToolRequest != nil {
				texts[i] += "request:" + part.ToolRequest.Ref
			}
			if part.ToolResponse != nil {
				texts[i] += "response:" + part.ToolResponse.Ref
			}
		}
	}
	return texts
}

func (s *AiAgentSessionServiceSuite) TestFailedAttemptKeepsCommittedMessages() {
	ctx, tdb := s.SetupTestDatabase()
	sessionFixture := s.newAiAgentSessionServiceFixture(ctx, tdb)
	failedTurn := sessionFixture.newFailedTurnFixture(ctx, 901)
	failedTurn.failAfterTool(s)

	// The last attempt fails the turn; its committed messages stay recorded against it.
	workErr := failedTurn.worker.Work(ctx, s.makeAgentTurnJob(failedTurn.turn, 3))
	s.Require().ErrorContains(workErr, "model unavailable")
	failed, failedErr := sessionFixture.tdb.Client(ctx).AgentTurn.Get(ctx, failedTurn.turn.ID)
	s.Require().NoError(failedErr)
	s.Equal(at.StatusFailed, failed.Status)
	s.Equal(
		[]string{"user:check the service", "model:request:check-1", "tool:response:check-1"},
		sessionFixture.turnMessageTexts(ctx, failed),
	)

	// A later turn's history is the completed turns only.
	next := sessionFixture.createAgentTurn(ctx, failedTurn.session, agentTurnSeed{
		riverJobID: 911,
		status:     at.StatusQueued,
		input:      &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("next")},
	})
	nextReply := ai.NewModelTextMessage("done")
	completed := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: append(append([]*ai.Message{}, failedTurn.history...), ai.NewUserTextMessage("next"), nextReply),
		},
		Response:     nextReply,
		FinishReason: aix.AgentFinishReasonStop,
	}
	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			s.Require().Len(params.State.Messages, 2, "history excludes the failed turn")
			s.Equal("test", params.State.Messages[0].Text())
			s.Equal("ready", params.State.Messages[1].Text())
		}).
		Return(completed, nil).
		Once()
	sessionFixture.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(failedTurn.worker.Work(ctx, s.makeAgentTurnJob(next, 1)))
}

func (s *AiAgentSessionServiceSuite) TestRetryResumesFromCommittedMessages() {
	ctx, tdb := s.SetupTestDatabase()
	sessionFixture := s.newAiAgentSessionServiceFixture(ctx, tdb)
	failedTurn := sessionFixture.newFailedTurnFixture(ctx, 921)
	failedTurn.failAfterTool(s)

	workErr := failedTurn.worker.Work(ctx, s.makeAgentTurnJob(failedTurn.turn, 1))
	s.Require().ErrorContains(workErr, "model unavailable")
	queued, queuedErr := sessionFixture.tdb.Client(ctx).AgentTurn.Get(ctx, failedTurn.turn.ID)
	s.Require().NoError(queuedErr)
	s.Equal(at.StatusQueued, queued.Status)

	// River's retry continues from the committed messages instead of the input.
	sessionFixture.msgs.EXPECT().PublishEphemeral(mock.Anything, mock.Anything).
		Run(func(ctx context.Context, value any) {
			event := value.(rezai.EventOnAgentTurnChunk)
			turn, lookupErr := sessionFixture.tdb.Client(ctx).AgentTurn.Get(ctx, event.AgentTurnId)
			s.Require().NoError(lookupErr)
			s.Require().NotNil(event.StartedAt)
			s.Equal(turn.StartedAt, event.StartedAt, "chunk identifies the persisted attempt")
		}).Return(nil).Once()
	reply := ai.NewModelTextMessage("The service is healthy")
	committed := []*ai.Message{failedTurn.input, failedTurn.toolCall, failedTurn.toolResp}
	completed := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: append(append(append([]*ai.Message{}, failedTurn.history...), committed...), reply),
		},
		Response:     reply,
		FinishReason: aix.AgentFinishReasonStop,
	}
	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			s.Require().NotNil(params.Input)
			s.Require().NotNil(params.Input.Message)
			s.Equal("check the service", params.Input.Message.Text(), "preserve the assignment for middleware")
			s.True(params.ContinueFromState)
			params.OnChunk(rez.AiAgentTurnChunk{ModelChunk: &ai.ModelResponseChunk{Content: []*ai.Part{ai.NewTextPart("prefix")}}})
			s.Nil(params.Input.Resume)
			s.Require().Len(params.State.Messages, 5)
			s.Equal("ready", params.State.Messages[1].Text())
			s.Equal("check the service", params.State.Messages[2].Text())
			s.Require().NotNil(params.State.Messages[4].Content[0].ToolResponse)
			s.Equal("check-1", params.State.Messages[4].Content[0].ToolResponse.Ref)
		}).
		Return(completed, nil).
		Once()
	sessionFixture.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(failedTurn.worker.Work(ctx, s.makeAgentTurnJob(queued, 2)))

	turn, turnErr := sessionFixture.tdb.Client(ctx).AgentTurn.Get(ctx, failedTurn.turn.ID)
	s.Require().NoError(turnErr)
	s.Equal(at.StatusCompleted, turn.Status)
	s.Equal(
		[]string{
			"user:check the service",
			"model:request:check-1",
			"tool:response:check-1",
			"model:The service is healthy",
		},
		sessionFixture.turnMessageTexts(ctx, turn),
	)
}

func (s *AiAgentSessionServiceSuite) TestToolIterationLimitIsNotRetriedAutomatically() {
	ctx, tdb := s.SetupTestDatabase()
	sessionFixture := s.newAiAgentSessionServiceFixture(ctx, tdb)
	failedTurn := sessionFixture.newFailedTurnFixture(ctx, 941)

	limited := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: append(append([]*ai.Message{}, failedTurn.history...), failedTurn.input, failedTurn.toolCall, failedTurn.toolResp),
		},
		FinishReason: aix.AgentFinishReasonFailed,
		Error:        status.Errorf(ai.ErrMaxTurnsExceeded, "exceeded maximum tool call iterations (%d)", 1),
	}
	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(limited, nil).
		Once()

	workErr := failedTurn.worker.Work(ctx, s.makeAgentTurnJob(failedTurn.turn, 1))
	var cancelErr *river.JobCancelError
	s.Require().ErrorAs(workErr, &cancelErr, "River must not retry the iteration limit")

	turn, turnErr := sessionFixture.tdb.Client(ctx).AgentTurn.Get(ctx, failedTurn.turn.ID)
	s.Require().NoError(turnErr)
	s.Equal(at.StatusFailed, turn.Status)
	s.Equal(string(aix.AgentFinishReasonFailed), turn.FinishReason)
	s.Require().NotNil(turn.Error)
	s.NotNil(turn.FinishedAt)
}

func (s *AiAgentSessionServiceSuite) TestAttemptEndInterruptsUnfinishedProviderReads() {
	ctx, tdb := s.SetupTestDatabase()
	sessionFixture := s.newAiAgentSessionServiceFixture(ctx, tdb)
	createService := sessionFixture.tdb.Client(ctx).KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service")
	service, serviceErr := createService.Save(ctx)
	s.Require().NoError(serviceErr)
	integrationID := sessionFixture.s.createTestIntegration(ctx, sessionFixture.tdb, "installation-1").ID
	createRead := func(turn *ent.AgentTurn, status provread.Status) *ent.ProviderRead {
		create := sessionFixture.tdb.Client(ctx).ProviderRead.Create().
			SetAgentSessionID(turn.AgentSessionID).
			SetAgentTurnID(turn.ID).
			SetAgentTurnAttemptID(uuid.New()).
			SetToolName(rezai.SearchLogsTool.Name()).
			SetSubjectEntityID(service.ID).
			SetIntegrationID(integrationID).
			SetInput([]byte(`{}`)).
			SetStatus(status)
		read, createErr := create.Save(ctx)
		s.Require().NoError(createErr)
		return read
	}
	requireReadStatus := func(read *ent.ProviderRead, status provread.Status, turn *ent.AgentTurn) {
		saved, getErr := sessionFixture.tdb.Client(ctx).ProviderRead.Get(ctx, read.ID)
		s.Require().NoError(getErr)
		s.Equal(status, saved.Status)
		if status == provread.StatusInterrupted {
			s.Require().NotNil(saved.Error)
			s.Equal(unfinishedProviderReadError, *saved.Error)
			s.Require().NotNil(saved.FinishedAt)
			s.Require().NotNil(turn.FinishedAt)
			s.WithinDuration(*turn.FinishedAt, *saved.FinishedAt, time.Millisecond, "the read ends when its turn did")
		}
	}

	// A turn cut off by the tool iteration limit interrupts the reads its attempt left running and keeps those that
	// finished.
	failedTurn := sessionFixture.newFailedTurnFixture(ctx, 961)
	var limitedRunning, limitedSucceeded *ent.ProviderRead
	limited := &rez.AiAgentInvocationResult{
		FinishReason: aix.AgentFinishReasonFailed,
		Error:        status.Errorf(ai.ErrMaxTurnsExceeded, "exceeded maximum tool call iterations (%d)", 1),
	}
	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			limitedRunning = createRead(params.Turn, provread.StatusRunning)
			limitedSucceeded = createRead(params.Turn, provread.StatusSucceeded)
		}).
		Return(limited, nil).
		Once()
	s.Require().Error(failedTurn.worker.Work(ctx, s.makeAgentTurnJob(failedTurn.turn, 1)))
	limitedTurn, limitedTurnErr := sessionFixture.tdb.Client(ctx).AgentTurn.Get(ctx, failedTurn.turn.ID)
	s.Require().NoError(limitedTurnErr)
	s.Require().Equal(at.StatusFailed, limitedTurn.Status)
	requireReadStatus(limitedRunning, provread.StatusInterrupted, limitedTurn)
	requireReadStatus(limitedSucceeded, provread.StatusSucceeded, limitedTurn)

	// An aborted turn interrupts the reads it left running.
	session := sessionFixture.createAgentSession(ctx, testAgentInput{})
	abortedTurn := sessionFixture.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID: 971,
		status:     at.StatusRunning,
		startedAt:  new(time.Now().UTC()),
	})
	abortedRunning := createRead(abortedTurn, provread.StatusRunning)
	sessionFixture.jobs.EXPECT().
		Cancel(mock.Anything, int64(971)).
		Return(nil).
		Once()
	aborted, abortErr := sessionFixture.service.AbortAgentTurn(ctx, abortedTurn.ID)
	s.Require().NoError(abortErr)
	requireReadStatus(abortedRunning, provread.StatusInterrupted, aborted)
}

func (s *AiAgentSessionServiceSuite) TestRetryingOlderTurnKeepsSequencesAndHistoryOrder() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := f.createAgentSession(ctx, testAgentInput{})
	for _, jobID := range []int64{1001, 1002, 1003, 1004} {
		f.jobs.EXPECT().
			Insert(mock.Anything, mock.Anything, mock.Anything).
			Return(s.makeJobInsertResult(jobID), nil).
			Once()
	}
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Times(3)

	request := func(text string) *ent.AgentTurn {
		input := &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage(text)}
		turn, requestErr := f.service.RequestAgentTurn(ctx, session.ID, &rez.RequestAiAgentTurnParams{Input: input})
		s.Require().NoError(requestErr, "request turn %q", text)
		return turn
	}
	invoke := func(wantState []string, result *rez.AiAgentInvocationResult) {
		runtime.EXPECT().
			InvokeAgentTurn(mock.Anything, mock.Anything).
			Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
				got := make([]string, len(params.State.Messages))
				for i, m := range params.State.Messages {
					got[i] = m.Text()
				}
				s.Equal(wantState, got, "invocation state")
			}).
			Return(result, nil).
			Once()
	}
	completed := func(messages ...*ai.Message) *rez.AiAgentInvocationResult {
		return &rez.AiAgentInvocationResult{
			State:        rez.AiAgentTurnState{Messages: messages},
			Response:     messages[len(messages)-1],
			FinishReason: aix.AgentFinishReasonStop,
		}
	}

	inputA, inputB := ai.NewUserTextMessage("a"), ai.NewUserTextMessage("b")
	stepA, replyA := ai.NewModelTextMessage("a step"), ai.NewModelTextMessage("a reply")
	replyB := ai.NewModelTextMessage("b reply")

	// Turn A fails on its last attempt after committing a step.
	turnA := request("a")
	invoke([]string{}, &rez.AiAgentInvocationResult{
		State:        rez.AiAgentTurnState{Messages: []*ai.Message{inputA, stepA}},
		FinishReason: aix.AgentFinishReasonFailed,
		Error:        errors.New("model unavailable"),
	})
	s.Require().Error(worker.Work(ctx, s.makeAgentTurnJob(turnA, 3)))

	// Turn B completes without A's messages.
	turnB := request("b")
	invoke([]string{}, completed(inputB, replyB))
	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(turnB, 1)))

	// A person retries A; it resumes from its step (its history is earlier turns only) and its output is
	// re-sequenced after B's messages.
	retriedA, retryErr := f.service.RetryAgentTurn(ctx, turnA.ID)
	s.Require().NoError(retryErr)
	invoke([]string{"a", "a step"}, completed(inputA, stepA, replyA))
	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(retriedA, 1)))

	// A new turn gets a free input sequence and its history keeps each turn's messages together.
	turnC := request("c")
	invoke([]string{"a", "a step", "a reply", "b", "b reply"}, completed(inputA, stepA, replyA, inputB, replyB, ai.NewUserTextMessage("c"), ai.NewModelTextMessage("c reply")))
	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(turnC, 1)))

	s.Equal([]string{"user:a", "model:a step", "model:a reply"}, f.turnMessageTexts(ctx, turnA))
	s.Equal([]string{"user:b", "model:b reply"}, f.turnMessageTexts(ctx, turnB))
	s.Equal([]string{"user:c", "model:c reply"}, f.turnMessageTexts(ctx, turnC))

	// The session's message list keeps each turn's messages together too.
	listParams := rez.ListAiAgentMessagesParams{
		ListParams: ent.ListParams{Page: 1, PageSize: 50},
		Predicates: []predicate.AgentMessage{agentmessage.AgentSessionID(session.ID)},
	}
	listed, listErr := f.service.ListAgentMessages(ctx, listParams)
	s.Require().NoError(listErr)
	listedTexts := make([]string, len(listed.Data))
	for i, m := range listed.Data {
		listedTexts[i] = rezai.GenkitMessage(m).Text()
	}
	s.Equal([]string{"a", "a step", "a reply", "b", "b reply", "c", "c reply"}, listedTexts)
}

// TestEarlierTurnsLargeToolResultsAreCompacted: the model sees an earlier turn's large tool result as a note,
// while its small results, the current turn's own results and every stored message stay whole.
func (s *AiAgentSessionServiceSuite) TestEarlierTurnsLargeToolResultsAreCompacted() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := f.createAgentSession(ctx, testAgentInput{})

	large := func(ref string) map[string]any {
		return map[string]any{"provider_read_ref": ref, "lines": strings.Repeat("upstream timeout ", 100)}
	}
	root := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID:   931,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	f.createAgentMessage(ctx, session, root, ai.NewModelMessage(
		ai.NewToolRequestPart(&ai.ToolRequest{Name: "search_logs", Ref: "logs-1"}),
		ai.NewToolRequestPart(&ai.ToolRequest{Name: "list_services", Ref: "find-1"}),
	))
	rootResults := f.createAgentMessage(ctx, session, root, ai.NewMessage(ai.RoleTool, nil,
		ai.NewToolResponsePart(&ai.ToolResponse{Name: "search_logs", Ref: "logs-1", Output: large("read-1")}),
		ai.NewToolResponsePart(&ai.ToolResponse{Name: "list_services", Ref: "find-1", Output: map[string]any{"text": "entity s-1 payments-api"}}),
	))

	// The queued turn's earlier attempt committed a large result of its own.
	turn := f.createAgentTurn(ctx, session, agentTurnSeed{
		riverJobID: 932,
		status:     at.StatusQueued,
		input:      &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("check again")},
	})
	f.createAgentMessage(ctx, session, turn, ai.NewModelMessage(ai.NewToolRequestPart(&ai.ToolRequest{Name: "search_logs", Ref: "logs-2"})))
	f.createAgentMessage(ctx, session, turn, ai.NewMessage(ai.RoleTool, nil,
		ai.NewToolResponsePart(&ai.ToolResponse{Name: "search_logs", Ref: "logs-2", Output: large("read-2")}),
	))

	reply := ai.NewModelTextMessage("done")
	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.InvokeAiAgentTurnParams) (*rez.AiAgentInvocationResult, error) {
			messages := params.State.Messages
			s.Require().Len(messages, 6)
			earlier := messages[2].Content
			s.Equal(map[string]any{
				"omitted":           "Result of a tool call in an earlier turn, removed to save space. Call the tool again if you need it.",
				"provider_read_ref": "read-1",
			}, earlier[0].ToolResponse.Output)
			s.Equal(map[string]any{"text": "entity s-1 payments-api"}, earlier[1].ToolResponse.Output, "a small result is kept whole")
			s.Equal(large("read-2"), messages[5].Content[0].ToolResponse.Output, "the current turn's results arrive whole")
			result := &rez.AiAgentInvocationResult{
				State:        rez.AiAgentTurnState{Messages: append(slices.Clone(messages), reply)},
				Response:     reply,
				FinishReason: aix.AgentFinishReasonStop,
			}
			return result, nil
		}).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(turn, 2)))

	stored, storedErr := f.tdb.Client(ctx).AgentMessage.Get(ctx, rootResults.ID)
	s.Require().NoError(storedErr)
	s.Equal(large("read-1"), rezai.GenkitMessage(stored).Content[0].ToolResponse.Output, "the earlier turn's stored result is unchanged")
	s.Equal(
		[]string{"user:check again", "model:request:logs-2", "tool:response:logs-2", "model:done"},
		f.turnMessageTexts(ctx, turn),
	)
}

func (s *AiAgentSessionServiceSuite) TestPruneTranscriptsPastRetention() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	client := f.tdb.Client(ctx)
	cutoff := time.Now().UTC().Add(-agentTranscriptRetention)
	// session creates a session at createdAt with turns finished at the given times, or queued for nil.
	session := func(createdAt time.Time, finishedAt ...*time.Time) (*ent.AgentSession, []*ent.AgentTurn) {
		created := f.createAgentSession(ctx, testAgentInput{Foo: "first prompt"})
		s.Require().NoError(client.AgentSession.UpdateOne(created).SetCreatedAt(createdAt).Exec(ctx))
		var turns []*ent.AgentTurn
		for _, finished := range finishedAt {
			seed := agentTurnSeed{status: at.StatusCompleted, finishedAt: finished}
			if finished == nil {
				seed.status = at.StatusQueued
			}
			turns = append(turns, f.createAgentTurn(ctx, created, seed))
		}
		return created, turns
	}

	expired, expiredTurns := session(cutoff.Add(-24*time.Hour), new(cutoff.Add(-time.Minute)))
	expiredTurn := expiredTurns[0]
	failTurn := client.AgentTurn.UpdateOne(expiredTurn).
		SetStatus(at.StatusFailed).
		SetInputTokens(1200)
	s.Require().NoError(failTurn.Exec(ctx))
	createArtifact := client.AgentArtifact.Create().
		SetAgentSessionID(expired.ID).
		SetName("notes").
		SetParts([]*ai.Part{ai.NewTextPart("raw log line")})
	s.Require().NoError(createArtifact.Exec(ctx))
	createService := client.KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service")
	service, serviceErr := createService.Save(ctx)
	s.Require().NoError(serviceErr)
	integrationID := f.s.createTestIntegration(ctx, f.tdb, "installation-1").ID
	createRead := func(highlight []schematypes.ProviderReadItem) *ent.ProviderRead {
		create := client.ProviderRead.Create().
			SetAgentSessionID(expired.ID).
			SetAgentTurnID(expiredTurn.ID).
			SetAgentTurnAttemptID(uuid.New()).
			SetToolName(rezai.SearchLogsTool.Name()).
			SetSubjectEntityID(service.ID).
			SetIntegrationID(integrationID).
			SetInput([]byte(`{}`)).
			SetStatus(provread.StatusSucceeded)
		if highlight != nil {
			create.SetHighlight(highlight)
		}
		read, createErr := create.Save(ctx)
		s.Require().NoError(createErr)
		return read
	}
	citedRead := createRead([]schematypes.ProviderReadItem{{Ref: "line-1", Text: "raw log line"}})
	uncitedRead := createRead(nil)

	recent, _ := session(cutoff.Add(-24*time.Hour), new(cutoff.Add(time.Minute)))
	queued, _ := session(cutoff.Add(-24*time.Hour), new(cutoff.Add(-time.Hour)), nil)
	neverRan, _ := session(cutoff.Add(-time.Minute))

	s.Require().NoError(f.service.pruneTranscripts(execution.NewSystemContext(ctx), jobs.PruneAgentTranscripts{}))

	for _, tc := range []struct {
		name    string
		session *ent.AgentSession
		pruned  bool
	}{
		{name: "finished before the cutoff", session: expired, pruned: true},
		{name: "finished after the cutoff", session: recent},
		{name: "with a queued turn", session: queued},
		{name: "created before the cutoff and never run", session: neverRan, pruned: true},
	} {
		stored, getErr := client.AgentSession.Get(ctx, tc.session.ID)
		s.Require().NoError(getErr)
		messages, countErr := client.AgentSession.QueryMessages(stored).Count(ctx)
		s.Require().NoError(countErr)
		s.Equal(tc.pruned, stored.TranscriptPrunedAt != nil, tc.name)
		s.Equal(tc.pruned, len(stored.Input) == 0, "%s: the first prompt is removed with the transcript", tc.name)
		s.Equal(tc.pruned, messages == 0, tc.name)
	}
	artifacts, artifactsErr := client.AgentSession.QueryArtifacts(expired).Count(ctx)
	s.Require().NoError(artifactsErr)
	s.Zero(artifacts)
	keptTurn, keptTurnErr := client.AgentTurn.Get(ctx, expiredTurn.ID)
	s.Require().NoError(keptTurnErr)
	s.Equal(1200, keptTurn.InputTokens, "the turn and its usage stay")
	prunedRead, prunedReadErr := client.ProviderRead.Get(ctx, citedRead.ID)
	s.Require().NoError(prunedReadErr)
	s.Empty(prunedRead.Highlight)
	s.NotNil(prunedRead.HighlightPrunedAt)
	keptRead, keptReadErr := client.ProviderRead.Get(ctx, uncitedRead.ID)
	s.Require().NoError(keptReadErr)
	s.Nil(keptRead.HighlightPrunedAt, "a read that cited no items had nothing removed")

	_, requestErr := f.service.RequestAgentTurn(ctx, expired.ID, &rez.RequestAiAgentTurnParams{
		Input: &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("continue")},
	})
	s.ErrorIs(requestErr, errs.ErrAgentSessionPruned)
	_, retryErr := f.service.RetryAgentTurn(ctx, expiredTurn.ID)
	s.ErrorIs(retryErr, errs.ErrAgentSessionPruned)
}

// recordTurnUsage stores a completed turn of a new session whose attempt started at startedAt and used the
// tokens. Package tests that need the organization's budget used record agentTokenBudget.
func (s *dbTestSuite) recordTurnUsage(ctx context.Context, tdb rez.Database, startedAt time.Time, inputTokens, cachedInputTokens, outputTokens int) {
	s.recordAgentTurnUsage(ctx, tdb, "test-agent", startedAt, inputTokens, cachedInputTokens, outputTokens)
}

// recordAgentTurnUsage is recordTurnUsage for a session of the named agent.
func (s *dbTestSuite) recordAgentTurnUsage(ctx context.Context, tdb rez.Database, agentName string, startedAt time.Time, inputTokens, cachedInputTokens, outputTokens int) {
	session, sessionErr := tdb.Client(ctx).AgentSession.Create().SetAgentName(agentName).Save(ctx)
	s.Require().NoError(sessionErr)
	createTurn := tdb.Client(ctx).AgentTurn.Create().
		SetAgentSessionID(session.ID).
		SetSequence(1).
		SetRiverJobID(1).
		SetStatus(at.StatusCompleted).
		SetStartedAt(startedAt).
		SetFinishedAt(startedAt).
		SetInputTokens(inputTokens).
		SetCachedInputTokens(cachedInputTokens).
		SetOutputTokens(outputTokens)
	s.Require().NoError(createTurn.Exec(ctx))
}

func (f *aiAgentSessionServiceFixture) requireBudgetUsed(ctx context.Context, used int, msgAndArgs ...any) {
	budget, budgetErr := f.service.GetAgentTokenBudget(ctx)
	f.s.Require().NoError(budgetErr)
	f.s.Equal(used, budget.UsedTokens, msgAndArgs...)
}

func (s *AiAgentSessionServiceSuite) TestAgentTokenBudgetCountsThisMonthsTurnsOfTheOrganization() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	otherCtx, _ := s.SetupTestDatabase()
	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)

	f.s.recordTurnUsage(ctx, f.tdb, now, 1000, 400, 100)
	f.s.recordTurnUsage(ctx, f.tdb, monthStart.Add(-time.Hour), 5000, 0, 500)
	f.s.recordTurnUsage(otherCtx, f.tdb, now, 7000, 0, 700)

	budget, budgetErr := f.service.GetAgentTokenBudget(ctx)
	s.Require().NoError(budgetErr)
	s.Equal(1100, budget.UsedTokens, "input, cached part included, and output of this month's turns")
	s.Equal(monthStart, budget.PeriodStart)
	s.Equal(monthStart.AddDate(0, 1, 0), budget.ResetsAt)
	s.False(rezai.TokenBudgetExhausted(*budget))
}

func (s *AiAgentSessionServiceSuite) TestAgentWorkIsRefusedAtTheBudget() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)

	earlier := f.createAgentSession(ctx, testAgentInput{})
	firstTurn := f.createAgentTurn(ctx, earlier, agentTurnSeed{riverJobID: 3001, status: at.StatusQueued})
	answered := f.createAgentSession(ctx, testAgentInput{})
	f.createAgentTurn(ctx, answered, agentTurnSeed{status: at.StatusCompleted, finishReason: string(aix.AgentFinishReasonStop)})
	failedSession := f.createAgentSession(ctx, testAgentInput{})
	failed := f.createAgentTurn(ctx, failedSession, agentTurnSeed{status: at.StatusFailed, error: errors.New("model unavailable")})
	f.s.recordTurnUsage(ctx, f.tdb, time.Now(), agentTokenBudget, 0, 0)

	_, createErr := f.service.CreateAgentSession(ctx, rez.CreateAiAgentSessionParams{AgentName: "test-agent", Input: testAgentInput{}})
	s.ErrorIs(createErr, errs.ErrAgentTokenBudgetUsed)
	s.Equal(errs.CodeConflict, errs.CodeOf(createErr))
	requestParams := &rez.RequestAiAgentTurnParams{Input: &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("and now?")}}
	_, requestErr := f.service.RequestAgentTurn(ctx, answered.ID, requestParams)
	s.ErrorIs(requestErr, errs.ErrAgentTokenBudgetUsed)
	s.Equal(1, f.countSessionTurns(ctx, answered.ID), "a refused request creates no turn")
	_, retryErr := f.service.RetryAgentTurn(ctx, failed.ID)
	s.ErrorIs(retryErr, errs.ErrAgentTokenBudgetUsed)

	// The first turn of a session created under budget runs, and runs again on its own after a failure that can
	// be retried.
	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(nil, errors.New("model unavailable")).
		Once()
	s.Require().Error(worker.Work(ctx, s.makeAgentTurnJob(firstTurn, 1)))
	requeued, requeuedErr := f.service.GetAgentTurn(ctx, firstTurn.ID)
	s.Require().NoError(requeuedErr)
	s.Equal(at.StatusQueued, requeued.Status)
	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(&rez.AiAgentInvocationResult{Response: ai.NewModelTextMessage("done"), FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(firstTurn, 2)))
	finished, finishedErr := f.service.GetAgentTurn(ctx, firstTurn.ID)
	s.Require().NoError(finishedErr)
	s.Equal(at.StatusCompleted, finished.Status)

	otherCtx, _ := s.SetupTestDatabase()
	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(s.makeJobInsertResult(3002), nil).
		Once()
	_, otherErr := f.service.CreateAgentSession(otherCtx, rez.CreateAiAgentSessionParams{AgentName: "test-agent", Input: testAgentInput{}})
	s.NoError(otherErr, "another organization's budget is its own")
}

func (s *AiAgentSessionServiceSuite) TestNonReactiveAgentIsRefusedAtItsOwnCap() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	f.s.recordAgentTurnUsage(ctx, f.tdb, rezai.LearningExtractorAgentName, time.Now(), nonReactiveAgentTokenBudgets[rezai.LearningExtractorAgentName], 0, 0)

	_, refusedErr := f.service.CreateAgentSession(ctx, rez.CreateAiAgentSessionParams{AgentName: rezai.LearningExtractorAgentName, Input: testAgentInput{}})
	s.ErrorIs(refusedErr, errs.ErrAgentClassTokenBudgetUsed)
	s.NotErrorIs(refusedErr, errs.ErrAgentTokenBudgetUsed, "the organization's budget is not used")

	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(s.makeJobInsertResult(3031), nil).
		Times(2)
	for _, agentName := range []string{rezai.InvestigationAgent.Name, rezai.ChatAgent.Name} {
		_, createErr := f.service.CreateAgentSession(ctx, rez.CreateAiAgentSessionParams{AgentName: agentName, Input: testAgentInput{}})
		s.NoError(createErr, "%s has its own budget", agentName)
	}

	f.s.recordTurnUsage(ctx, f.tdb, time.Now(), agentTokenBudget, 0, 0)
	_, investigationErr := f.service.CreateAgentSession(ctx, rez.CreateAiAgentSessionParams{AgentName: rezai.InvestigationAgent.Name, Input: testAgentInput{}})
	s.ErrorIs(investigationErr, errs.ErrAgentTokenBudgetUsed, "the organization's budget bounds every agent")
}

func (s *AiAgentSessionServiceSuite) TestTurnRetriedInALaterMonthCountsItsRetry() {
	ctx, tdb := s.SetupTestDatabase()
	sessionFixture := s.newAiAgentSessionServiceFixture(ctx, tdb)
	now := time.Now().UTC()
	lastMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Add(-time.Hour)
	// failedLastMonth is a turn that failed last month after using the tokens.
	failedLastMonth := func(jobID int64, inputTokens int) *failedTurnFixture {
		failedTurn := sessionFixture.newFailedTurnFixture(ctx, jobID)
		failTurn := sessionFixture.tdb.Client(ctx).AgentTurn.UpdateOne(failedTurn.turn).
			SetStatus(at.StatusFailed).
			SetError("model unavailable").
			SetCreatedAt(lastMonth).
			SetStartedAt(lastMonth).
			SetFinishedAt(lastMonth).
			SetInputTokens(inputTokens)
		s.Require().NoError(failTurn.Exec(ctx))
		return failedTurn
	}
	failedTurn := failedLastMonth(3011, 1000)
	sessionFixture.requireBudgetUsed(ctx, 0)

	sessionFixture.jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(s.makeJobInsertResult(3013), nil).
		Once()
	retried, retryErr := sessionFixture.service.RetryAgentTurn(ctx, failedTurn.turn.ID)
	s.Require().NoError(retryErr)
	sessionFixture.requireBudgetUsed(ctx, 1000, "a retry waiting in the queue counts what the turn used")
	failedTurn.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(s.reportTurnUsage("test/model", 250, 0, 50, 0)).
		Return(&rez.AiAgentInvocationResult{Response: ai.NewModelTextMessage("done"), FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	sessionFixture.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(failedTurn.worker.Work(ctx, s.makeAgentTurnJob(retried, 1)))

	// The turn's tokens are summed across attempts, so they count in the month its latest attempt started.
	sessionFixture.requireBudgetUsed(ctx, 1300)

	s.Run("aborted queued retry does not keep counting without a start time", func() {
		abortedFixture := failedLastMonth(3015, 900)

		sessionFixture.jobs.EXPECT().
			Insert(mock.Anything, mock.Anything, mock.Anything).
			Return(s.makeJobInsertResult(3016), nil).
			Once()
		retriedAborted, retryAbortedErr := sessionFixture.service.RetryAgentTurn(ctx, abortedFixture.turn.ID)
		s.Require().NoError(retryAbortedErr)
		sessionFixture.requireBudgetUsed(ctx, 2200)

		sessionFixture.jobs.EXPECT().
			Cancel(mock.Anything, int64(3016)).
			Return(nil).
			Once()
		_, abortErr := sessionFixture.service.AbortAgentTurn(ctx, retriedAborted.ID)
		s.Require().NoError(abortErr)
		sessionFixture.requireBudgetUsed(ctx, 1300)
	})
}

func (s *AiAgentSessionServiceSuite) TestThirdRunningTurnOfAnOrganizationWaits() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	otherCtx, _ := s.SetupTestDatabase()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	startedAt := time.Now()
	for range maxRunningAgentTurns {
		running := f.createAgentSession(ctx, testAgentInput{})
		f.createAgentTurn(ctx, running, agentTurnSeed{status: at.StatusRunning, startedAt: &startedAt})
	}
	waiting := f.createAgentTurn(ctx, f.createAgentSession(ctx, testAgentInput{}), agentTurnSeed{riverJobID: 3021, status: at.StatusQueued})
	other := f.createAgentTurn(otherCtx, f.createAgentSession(otherCtx, testAgentInput{}), agentTurnSeed{riverJobID: 3022, status: at.StatusQueued})

	waitErr := worker.Work(ctx, s.makeAgentTurnJob(waiting, 1))
	s.ErrorIs(waitErr, &river.JobSnoozeError{})
	stillQueued, queuedErr := f.service.GetAgentTurn(ctx, waiting.ID)
	s.Require().NoError(queuedErr)
	s.Equal(at.StatusQueued, stillQueued.Status)

	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(&rez.AiAgentInvocationResult{Response: ai.NewModelTextMessage("done"), FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(otherCtx, s.makeAgentTurnJob(other, 1)), "another organization's turn is not held")
}

func (s *AiAgentSessionServiceSuite) TestRunningNonReactiveTurnLeavesTheOtherForReactiveAgents() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	namedSession := func(agentName string) *ent.AgentSession {
		session, createErr := f.tdb.Client(ctx).AgentSession.Create().SetAgentName(agentName).Save(ctx)
		s.Require().NoError(createErr)
		return session
	}
	startedAt := time.Now()
	f.createAgentTurn(ctx, namedSession(rezai.LearningExtractorAgentName), agentTurnSeed{status: at.StatusRunning, startedAt: &startedAt})
	extraction := f.createAgentTurn(ctx, namedSession(rezai.LearningExtractorAgentName), agentTurnSeed{riverJobID: 3041, status: at.StatusQueued})
	investigation := f.createAgentTurn(ctx, namedSession(rezai.InvestigationAgent.Name), agentTurnSeed{riverJobID: 3042, status: at.StatusQueued})

	waitErr := worker.Work(ctx, s.makeAgentTurnJob(extraction, 1))
	s.ErrorIs(waitErr, &river.JobSnoozeError{}, "a second non-reactive turn waits")
	stillQueued, queuedErr := f.service.GetAgentTurn(ctx, extraction.ID)
	s.Require().NoError(queuedErr)
	s.Equal(at.StatusQueued, stillQueued.Status)

	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(&rez.AiAgentInvocationResult{Response: ai.NewModelTextMessage("done"), FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(investigation, 1)))
	finished, finishedErr := f.service.GetAgentTurn(ctx, investigation.ID)
	s.Require().NoError(finishedErr)
	s.Equal(at.StatusCompleted, finished.Status, "the investigation turn runs beside the non-reactive one")
}

func (s *AiAgentSessionServiceSuite) TestNonReactiveTurnQueuedUnderBudgetIsRefusedWhenClaimedOverIt() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, runtime, f.service)
	s.Require().NoError(workerErr)
	f.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(s.makeJobInsertResult(3051), nil).
		Once()
	params := rez.CreateAiAgentSessionParams{AgentName: rezai.LearningExtractorAgentName, Input: testAgentInput{}}
	session, createErr := f.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr, "the session is created under its agent's cap")
	queued, queuedErr := f.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(queuedErr)
	// Another extraction used the rest of the cap before this turn's claim.
	f.s.recordAgentTurnUsage(ctx, f.tdb, rezai.LearningExtractorAgentName, time.Now(), nonReactiveAgentTokenBudgets[rezai.LearningExtractorAgentName], 0, 0)

	s.Require().NoError(worker.Work(ctx, s.makeAgentTurnJob(queued, 1)), "the agent is not invoked")
	refused, refusedErr := f.service.GetAgentTurn(ctx, queued.ID)
	s.Require().NoError(refusedErr)
	s.Equal(at.StatusFailed, refused.Status, "another attempt would be refused the same way")
	s.Equal(rezai.AgentTurnFinishReasonBudget, refused.FinishReason)
	s.Require().NotNil(refused.Error)
	s.Equal(errs.ErrAgentClassTokenBudgetUsed.Error(), *refused.Error)
	s.Zero(refused.InputTokens)
}

func (s *AiAgentSessionServiceSuite) TestRetriedAttemptKeepsEarlierAttemptsOfferedTools() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, f.tdb, f.msgs, nil, f.service)
	s.Require().NoError(workerErr)
	turn := f.createAgentTurn(ctx, f.createAgentSession(ctx, testAgentInput{}), agentTurnSeed{status: at.StatusRunning})
	attempt := func(usage rezai.TurnUsage) {
		current, getErr := f.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
		s.Require().NoError(getErr)
		s.Require().NoError(worker.addOfferedTools(f.tdb.Client(ctx), current, usage).Exec(ctx))
	}

	attempt(rezai.TurnUsage{ModelCalls: 1, OfferedTools: []string{"read_entity", "read_signal_metric"}})
	attempt(rezai.TurnUsage{})
	attempt(rezai.TurnUsage{ModelCalls: 1, OfferedTools: []string{"publish_investigation_answer", "read_entity"}})

	saved, getErr := f.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
	s.Require().NoError(getErr)
	s.Equal([]string{"publish_investigation_answer", "read_entity", "read_signal_metric"}, saved.OfferedTools,
		"the kept messages' calls stay among the turn's offered tools")
}

// fastClaimChecks makes the worker recheck its claim and give up on a stopped invocation within milliseconds.
func (f *failedTurnFixture) fastClaimChecks() time.Duration {
	f.worker.claimCheckInterval = 20 * time.Millisecond
	f.worker.stopGrace = 50 * time.Millisecond
	return f.worker.claimCheckInterval + f.worker.stopGrace
}

// completedResult is a successful invocation that replies after the turn's input.
func (f *failedTurnFixture) completedResult(reply *ai.Message) *rez.AiAgentInvocationResult {
	return &rez.AiAgentInvocationResult{
		State:        rez.AiAgentTurnState{Messages: append(append([]*ai.Message{}, f.history...), f.input, reply)},
		Response:     reply,
		FinishReason: aix.AgentFinishReasonStop,
	}
}

func (s *AiAgentSessionServiceSuite) TestAbortAndCompletionKeepWhicheverCommitsFirst() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)

	s.Run("abort commits first", func() {
		turnFixture := f.newFailedTurnFixture(ctx, 2001)
		f.jobs.EXPECT().
			Cancel(mock.Anything, turnFixture.turn.RiverJobID).
			Return(nil).
			Once()
		turnFixture.runtime.EXPECT().
			InvokeAgentTurn(mock.Anything, mock.Anything).
			Run(func(context.Context, rez.InvokeAiAgentTurnParams) {
				_, abortErr := f.service.AbortAgentTurn(ctx, turnFixture.turn.ID)
				s.Require().NoError(abortErr)
			}).
			Return(turnFixture.completedResult(ai.NewModelTextMessage("late conclusion")), nil).
			Once()

		workErr := turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 1))
		s.Require().ErrorIs(workErr, &river.JobCancelError{})
		saved, savedErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
		s.Require().NoError(savedErr)
		s.Equal(at.StatusAborted, saved.Status)
		s.Equal(string(aix.AgentFinishReasonAborted), saved.FinishReason)
		s.Equal([]string{"user:check the service"}, f.turnMessageTexts(ctx, saved), "the late result is not saved")
	})

	s.Run("completion commits first", func() {
		turnFixture := f.newFailedTurnFixture(ctx, 2011)
		turnFixture.runtime.EXPECT().
			InvokeAgentTurn(mock.Anything, mock.Anything).
			Return(turnFixture.completedResult(ai.NewModelTextMessage("conclusion")), nil).
			Once()
		f.msgs.EXPECT().
			Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
			Return(nil).
			Once()
		s.Require().NoError(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 1)))

		_, abortErr := f.service.AbortAgentTurn(ctx, turnFixture.turn.ID)
		s.Require().ErrorIs(abortErr, errs.ErrConflict)
		saved, savedErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
		s.Require().NoError(savedErr)
		s.Equal(at.StatusCompleted, saved.Status)
		s.Equal([]string{"user:check the service", "model:conclusion"}, f.turnMessageTexts(ctx, saved))
	})
}

func (s *AiAgentSessionServiceSuite) TestAbortWhoseSignalIsLostStopsTheAttemptAtItsClaimCheck() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	turnFixture := f.newFailedTurnFixture(ctx, 2101)
	maxStopDelay := turnFixture.fastClaimChecks()

	// The signal is lost: cancelling the job does not reach the worker.
	f.jobs.EXPECT().
		Cancel(mock.Anything, turnFixture.turn.RiverJobID).
		Return(nil).
		Once()
	started := make(chan struct{})
	release := make(chan struct{})
	lateOutputDone := make(chan struct{})
	turnFixture.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			close(started)
			// A tool that ignores cancellation keeps the invocation going until it is released.
			<-release
			params.OnChunk(rez.AiAgentTurnChunk{ModelChunk: &ai.ModelResponseChunk{Content: []*ai.Part{ai.NewTextPart("late")}}})
			close(lateOutputDone)
		}).
		Return(turnFixture.completedResult(ai.NewModelTextMessage("late conclusion")), nil).
		Once()

	worked := make(chan error, 1)
	go func() {
		worked <- turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 1))
	}()
	<-started
	_, abortErr := f.service.AbortAgentTurn(ctx, turnFixture.turn.ID)
	s.Require().NoError(abortErr)
	abortedAt := time.Now()

	select {
	case workErr := <-worked:
		s.Less(time.Since(abortedAt), maxStopDelay+time.Second, "the attempt stops within its claim check and grace")
		s.Require().ErrorIs(workErr, &river.JobCancelError{})
	case <-time.After(10 * time.Second):
		s.FailNow("the attempt kept running after its turn was aborted")
	}

	// The abandoned invocation's late output is neither streamed nor saved.
	close(release)
	<-lateOutputDone
	saved, savedErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
	s.Require().NoError(savedErr)
	s.Equal(at.StatusAborted, saved.Status)
	s.Equal([]string{"user:check the service"}, f.turnMessageTexts(ctx, saved))
}

func (s *AiAgentSessionServiceSuite) TestExpiredClaimIsReplacedAndTheReplacedAttemptIsRefused() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	turnFixture := f.newFailedTurnFixture(ctx, 2201)
	reads := NewProviderReadService(tdb, test.NewClock(time.Now()))
	createService := tdb.Client(ctx).KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service")
	service, serviceErr := createService.Save(ctx)
	s.Require().NoError(serviceErr)

	// The first attempt claims the turn and starts a read, then its worker stops renewing its claim.
	job := s.makeAgentTurnJob(turnFixture.turn, 1)
	stopped, claimErr := turnFixture.worker.claimAgentTurn(ctx, job)
	s.Require().NoError(claimErr)
	readParams := rez.StartProviderReadParams{
		AgentTurnID:        turnFixture.turn.ID,
		AgentTurnAttemptID: stopped.attemptID,
		ToolName:           rezai.SearchLogsTool.Name(),
		SubjectEntityID:    &service.ID,
		IntegrationID:      f.s.createTestIntegration(ctx, tdb, "installation-1").ID,
		Input:              json.RawMessage(`{}`),
	}
	unresolved, _, startErr := reads.StartProviderRead(ctx, readParams)
	s.Require().NoError(startErr)

	// A delivery within the claim's lease waits for it.
	s.Require().ErrorIs(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 2)), &river.JobSnoozeError{})

	lapse := tdb.Client(ctx).AgentTurn.UpdateOneID(turnFixture.turn.ID).
		SetAttemptRenewedAt(time.Now().UTC().Add(-2 * agentTurnClaimLease))
	s.Require().NoError(lapse.Exec(ctx))

	// River's recovery delivers the job again. The replacement takes a new claim and makes no read on its own.
	turnFixture.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			s.Require().NotNil(params.Turn.AttemptID)
			s.NotEqual(stopped.attemptID, *params.Turn.AttemptID)
		}).
		Return(turnFixture.completedResult(ai.NewModelTextMessage("conclusion")), nil).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 2)))

	interrupted, readErr := tdb.Client(ctx).ProviderRead.Get(ctx, unresolved.ID)
	s.Require().NoError(readErr)
	s.Equal(provread.StatusInterrupted, interrupted.Status, "the stopped attempt's read has no outcome")
	used, countErr := reads.CountTurnProviderReads(ctx, turnFixture.turn.ID)
	s.Require().NoError(countErr)
	s.Equal(1, used, "the replacement repeats no read")

	// The replaced attempt's late response and result change nothing.
	lateRead := rez.FinishProviderReadParams{ID: unresolved.ID, Read: json.RawMessage(`{}`)}
	s.Require().ErrorIs(reads.FinishProviderRead(ctx, lateRead), errs.ErrAgentTurnAttemptEnded)
	_, _, lateStartErr := reads.StartProviderRead(ctx, readParams)
	s.Require().ErrorIs(lateStartErr, errs.ErrAgentTurnAttemptEnded)
	late := turnFixture.completedResult(ai.NewModelTextMessage("stale conclusion"))
	_, staleSaveErr := turnFixture.worker.saveInvocationResult(ctx, job, stopped, late, rezai.TurnUsage{}, nil)
	s.Require().ErrorIs(staleSaveErr, errAgentTurnAttemptReplaced)
	saved, savedErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
	s.Require().NoError(savedErr)
	s.Equal(at.StatusCompleted, saved.Status)
	s.Equal([]string{"user:check the service", "model:conclusion"}, f.turnMessageTexts(ctx, saved))
	stillInterrupted, rereadErr := tdb.Client(ctx).ProviderRead.Get(ctx, unresolved.ID)
	s.Require().NoError(rereadErr)
	s.Equal(provread.StatusInterrupted, stillInterrupted.Status)
}

func (s *AiAgentSessionServiceSuite) TestTurnThatUsedItsBudgetIsRefusedFurtherModelCalls() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	turnFixture := f.newFailedTurnFixture(ctx, 2301)
	// Earlier attempts used all but the cost of the turn's largest call.
	spent := tdb.Client(ctx).AgentTurn.UpdateOneID(turnFixture.turn.ID).
		SetInputTokens(rezai.MaxModelTokensPerTurn - 50_000).
		SetPeakInputTokens(40_000)
	s.Require().NoError(spent.Exec(ctx))

	turnFixture.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ rez.InvokeAiAgentTurnParams) (*rez.AiAgentInvocationResult, error) {
			s.Require().NoError(rezai.AdmitModelCall(ctx), "the turn has room for one more call")
			rezai.AddModelUsage(ctx, "test/model", 45_000, 0, 1_000)
			refusal := rezai.AdmitModelCall(ctx)
			s.Require().ErrorIs(refusal, errs.ErrAgentTurnBudgetUsed)
			return &rez.AiAgentInvocationResult{FinishReason: aix.AgentFinishReasonFailed, Error: refusal}, nil
		}).
		Once()
	s.Require().Error(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 1)))

	refused, refusedErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
	s.Require().NoError(refusedErr)
	s.Equal(at.StatusFailed, refused.Status, "another attempt would be refused the same way")
	s.Equal(rezai.AgentTurnFinishReasonTurnBudget, refused.FinishReason)
	s.Equal(rezai.MaxModelTokensPerTurn-4_000, refused.InputTokens+refused.OutputTokens)
	s.Equal(1, refused.ModelCalls)
}

func (s *AiAgentSessionServiceSuite) TestModelCallsAreRecordedOnceEachAndKeptAfterAbort() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	turnFixture := f.newFailedTurnFixture(ctx, 2401)
	f.jobs.EXPECT().
		Cancel(mock.Anything, turnFixture.turn.RiverJobID).
		Return(nil).
		Once()
	turnFixture.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(ctx context.Context, params rez.InvokeAiAgentTurnParams) {
			rezai.AddModelUsage(ctx, "test/model", 100, 60, 10)
			recorded, getErr := tdb.Client(ctx).AgentTurn.Get(ctx, params.Turn.ID)
			s.Require().NoError(getErr)
			s.Equal(100, recorded.InputTokens, "a call is on the turn as soon as it returns")

			_, abortErr := f.service.AbortAgentTurn(ctx, params.Turn.ID)
			s.Require().NoError(abortErr)
			s.Require().ErrorIs(rezai.AdmitModelCall(ctx), errs.ErrAgentTurnAttemptEnded, "no call is sent after the abort")
			// A call in flight when the turn was aborted returns late; what it used is kept.
			rezai.AddModelUsage(ctx, "test/model", 200, 0, 20)
		}).
		Return(turnFixture.completedResult(ai.NewModelTextMessage("late")), nil).
		Once()
	s.Require().ErrorIs(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 1)), &river.JobCancelError{})

	aborted, abortedErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
	s.Require().NoError(abortedErr)
	s.Equal(at.StatusAborted, aborted.Status)
	s.Equal(2, aborted.ModelCalls)
	f.requireTurnUsage(ctx, aborted.ID, "test/model", 300, 60, 30)
}

func (s *AiAgentSessionServiceSuite) TestRetryAnswersUnmatchedToolRequestsAsInterrupted() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	turnFixture := f.newFailedTurnFixture(ctx, 2401)

	// The attempt commits a tool request, then fails before the tool's outcome is recorded.
	failed := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: append(append([]*ai.Message{}, turnFixture.history...), turnFixture.input, turnFixture.toolCall),
		},
		FinishReason: aix.AgentFinishReasonFailed,
		Error:        errors.New("worker stopped"),
	}
	turnFixture.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(failed, nil).
		Once()
	s.Require().Error(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 1)))

	// The next attempt resumes from the committed history, with the request answered as interrupted rather
	// than run again.
	reply := ai.NewModelTextMessage("The check was interrupted; asking again is up to the model.")
	turnFixture.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, params rez.InvokeAiAgentTurnParams) (*rez.AiAgentInvocationResult, error) {
			s.True(params.ContinueFromState)
			s.Require().Len(params.State.Messages, 5)
			resumed := params.State.Messages[4]
			s.Equal(ai.RoleTool, resumed.Role)
			s.Require().Len(resumed.Content, 1)
			response := resumed.Content[0].ToolResponse
			s.Require().NotNil(response)
			s.Equal("check-1", response.Ref)
			s.Contains(response.Output, "interrupted")
			return &rez.AiAgentInvocationResult{
				State:        rez.AiAgentTurnState{Messages: append(append([]*ai.Message{}, params.State.Messages...), reply)},
				Response:     reply,
				FinishReason: aix.AgentFinishReasonStop,
			}, nil
		}).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 2)))

	saved, savedErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
	s.Require().NoError(savedErr)
	s.Equal(at.StatusCompleted, saved.Status)
	s.Equal(
		[]string{
			"user:check the service",
			"model:request:check-1",
			"tool:response:check-1",
			"model:" + reply.Text(),
		},
		f.turnMessageTexts(ctx, saved),
	)
}

func (s *AiAgentSessionServiceSuite) TestDeletedSessionStopsItsWorkAndStaysDeleted() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	turnFixture := f.newFailedTurnFixture(ctx, 2501)
	job := s.makeAgentTurnJob(turnFixture.turn, 1)
	running, claimErr := turnFixture.worker.claimAgentTurn(ctx, job)
	s.Require().NoError(claimErr)

	f.jobs.EXPECT().
		Cancel(mock.Anything, turnFixture.turn.RiverJobID).
		Return(nil).
		Once()
	s.Require().NoError(f.service.DeleteAgentSession(ctx, turnFixture.session.ID))

	aborted, abortedErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
	s.Require().NoError(abortedErr)
	s.Equal(at.StatusAborted, aborted.Status, "deletion aborts the running turn")
	deleted, deletedErr := tdb.Client(ctx).AgentSession.Get(ctx, turnFixture.session.ID)
	s.Require().NoError(deletedErr)
	s.NotNil(deleted.DeletedAt)
	s.Empty(deleted.Input)
	requireNoContent := func(msgAndArgs ...any) {
		messages, countErr := tdb.Client(ctx).AgentSession.QueryMessages(deleted).Count(ctx)
		s.Require().NoError(countErr)
		s.Zero(messages, msgAndArgs...)
	}
	requireNoContent("deletion removes the transcript")

	// The running attempt's late completion and a stale delivery of its job restore nothing.
	late := turnFixture.completedResult(ai.NewModelTextMessage("late conclusion"))
	_, lateErr := turnFixture.worker.saveInvocationResult(ctx, job, running, late, rezai.TurnUsage{}, nil)
	s.Require().Error(lateErr)
	s.Require().ErrorIs(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 2)), &river.JobCancelError{})
	requireNoContent("no stale work restores the transcript")
	stillAborted, rereadErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnFixture.turn.ID)
	s.Require().NoError(rereadErr)
	s.Equal(at.StatusAborted, stillAborted.Status)

	_, requestErr := f.service.RequestAgentTurn(ctx, turnFixture.session.ID, &rez.RequestAiAgentTurnParams{
		Input: &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("continue")},
	})
	s.ErrorIs(requestErr, errs.ErrAgentSessionDeleted)
	_, retryErr := f.service.RetryAgentTurn(ctx, turnFixture.turn.ID)
	s.ErrorIs(retryErr, errs.ErrAgentSessionDeleted)
	_, getErr := f.service.GetAgentSession(ctx, turnFixture.session.ID)
	s.ErrorIs(getErr, errs.ErrNotFound)

	s.Require().NoError(f.service.DeleteAgentSession(ctx, turnFixture.session.ID), "deleting again is safe")
}

func (s *AiAgentSessionServiceSuite) TestTurnContinuesWithoutAViewerAndItsCommittedStateCanBeRead() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newAiAgentSessionServiceFixture(ctx, tdb)
	turnFixture := f.newFailedTurnFixture(ctx, 2601)

	// No viewer receives the streamed chunk; the turn goes on regardless.
	f.msgs.EXPECT().
		PublishEphemeral(mock.Anything, mock.IsType(rezai.EventOnAgentTurnChunk{})).
		Return(errors.New("no subscriber")).
		Once()
	reply := ai.NewModelTextMessage("The service is healthy")
	turnFixture.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			params.OnChunk(rez.AiAgentTurnChunk{ModelChunk: &ai.ModelResponseChunk{Content: []*ai.Part{ai.NewTextPart("The service")}}})
		}).
		Return(turnFixture.completedResult(reply), nil).
		Once()
	f.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(turnFixture.worker.Work(ctx, s.makeAgentTurnJob(turnFixture.turn, 1)))

	// A viewer that reconnects reads the committed reply it missed as chunks.
	listed, listErr := f.service.ListAgentMessages(ctx, rez.ListAiAgentMessagesParams{
		Predicates: []predicate.AgentMessage{agentmessage.AgentTurnID(turnFixture.turn.ID)},
	})
	s.Require().NoError(listErr)
	texts := make([]string, 0, len(listed.Data))
	for _, msg := range listed.Data {
		texts = append(texts, rezai.GenkitMessage(msg).Text())
	}
	s.Contains(texts, reply.Text())
}
