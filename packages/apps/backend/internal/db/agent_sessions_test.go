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
	"github.com/stretchr/testify/require"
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
	test.Suite
}

func TestAiAgentSessionServiceSuite(t *testing.T) {
	suite.Run(t, &AiAgentSessionServiceSuite{
		Suite: test.NewSuite(),
	})
}

type agentSessionFixture struct {
	tdb     rez.Database
	jobs    *mocks.MockJobService
	msgs    *mocks.MockMessageQueue
	service *AiAgentSessionService
}

func (s *AiAgentSessionServiceSuite) newAgentSessionFixture() (context.Context, *agentSessionFixture) {
	ctx, tdb := s.SetupTestDatabase()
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
	return ctx, &agentSessionFixture{
		tdb:     tdb,
		jobs:    jobService,
		msgs:    messageService,
		service: service,
	}
}

func (s *AiAgentSessionServiceSuite) createAgentSession(ctx context.Context, tdb rez.Database, input rez.AiInput) *ent.AgentSession {
	inputJson, jsonErr := json.Marshal(input)
	s.Require().NoError(jsonErr)

	createSession := tdb.Client(ctx).AgentSession.Create().
		SetAgentName("test-agent").
		SetInput(inputJson)
	session, createErr := createSession.Save(ctx)
	s.Require().NoError(createErr)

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
}

func (s *AiAgentSessionServiceSuite) createAgentTurn(ctx context.Context, tdb rez.Database, session *ent.AgentSession, seed agentTurnSeed) *ent.AgentTurn {
	if seed.id == uuid.Nil {
		seed.id = uuid.New()
	}
	if seed.input == nil {
		seed.input = &rez.AiAgentTurnInput{
			Message: ai.NewUserTextMessage("test"),
		}
	}

	input, inputErr := normalizeAgentTurnInput(seed.input, true)
	s.Require().NoError(inputErr)

	turn, txErr := ent.WithTxReturning(ctx, tdb, func(ctx context.Context, client *ent.Client) (*ent.AgentTurn, error) {
		sess, sessErr := client.AgentSession.Get(ctx, session.ID)
		s.Require().NoError(sessErr)

		numTurns, numTurnsErr := sess.QueryTurns().Count(ctx)
		s.Require().NoError(numTurnsErr)
		numMsgs, numMsgsErr := sess.QueryMessages().Count(ctx)
		s.Require().NoError(numMsgsErr)

		createTurn := client.AgentTurn.Create().
			SetID(seed.id).
			SetAgentSessionID(session.ID).
			SetRiverJobID(seed.riverJobID).
			SetSequence(numTurns + 1).
			SetStatus(seed.status).
			SetNillableStartedAt(seed.startedAt).
			SetNillableFinishedAt(seed.finishedAt)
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
		s.Require().NoError(createdTurnErr)

		if inputMsg := seed.input.Message; inputMsg != nil {
			createMsg := client.AgentMessage.Create().
				SetAgentSessionID(session.ID).
				SetAgentTurnID(createdTurn.ID).
				SetSequence(numMsgs + 1).
				SetRole(agentmessage.Role(inputMsg.Role)).
				SetContent(inputMsg.Content).
				SetMetadata(inputMsg.Metadata)
			createdMsg, createdMsgErr := createMsg.Save(ctx)
			s.Require().NoError(createdMsgErr)

			updateCreatedTurn := createdTurn.Update().
				SetInputMessageID(createdMsg.ID)
			var updateInputMessageErr error
			createdTurn, updateInputMessageErr = updateCreatedTurn.Save(ctx)
			s.Require().NoError(updateInputMessageErr)

			createdTurn.Edges.Messages = append(createdTurn.Edges.Messages, createdMsg)
		}

		return createdTurn, nil
	})
	s.Require().NoError(txErr)

	return turn
}

func (s *AiAgentSessionServiceSuite) createAgentMessage(ctx context.Context, tdb rez.Database, session *ent.AgentSession, turn *ent.AgentTurn, msg *ai.Message) *ent.AgentMessage {
	numMsgs, countErr := tdb.Client(ctx).AgentSession.QueryMessages(session).Count(ctx)
	s.Require().NoError(countErr)

	createMsg := tdb.Client(ctx).AgentMessage.Create().
		SetAgentSessionID(session.ID).
		SetAgentTurnID(turn.ID).
		SetSequence(numMsgs + 1).
		SetRole(agentmessage.Role(msg.Role)).
		SetContent(msg.Content).
		SetMetadata(msg.Metadata)
	createdMsg, createErr := createMsg.Save(ctx)
	s.Require().NoError(createErr)

	return createdMsg
}

func makeAgentTurnJob(turn *ent.AgentTurn, attempt int) *river.Job[jobs.InvokeAgentTurn] {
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

func makeJobInsertResult(id int64) *rivertype.JobInsertResult {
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
	ctx, h := s.newAgentSessionFixture()

	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(makeJobInsertResult(101), nil).
		Once()

	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input: testAgentInput{
			Foo: "bar",
		},
		Metadata: map[string]any{"baz": "123"},
	}

	session, createErr := h.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)
	s.Require().NotNil(session)
	s.Equal("test-agent", session.AgentName)
	s.Equal("123", session.Metadata["baz"])

	firstTurn, firstTurnErr := h.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(firstTurnErr)
	s.Equal(1, firstTurn.Sequence)
	s.Equal(at.StatusQueued, firstTurn.Status)
	s.Equal(int64(101), firstTurn.RiverJobID)
	s.Nil(firstTurn.InputMessageID, "the first turn takes its input from the session")
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionCreatesRequestedBindings() {
	ctx, h := s.newAgentSessionFixture()
	resourceRef := uuid.NewString()

	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(makeJobInsertResult(101), nil).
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

	session, createErr := h.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)
	s.Require().NotNil(session)

	bindingPreds := []predicate.AgentSessionBinding{
		asb.Provider(bindingParams.Provider),
		asb.ProviderNamespace(bindingParams.ProviderNamespace),
		asb.ProviderResourceRef(resourceRef),
	}
	binding, bindingErr := h.service.LookupAgentSessionBinding(ctx, bindingPreds...)
	s.Require().NoError(bindingErr)
	s.Equal(session.ID, binding.AgentSessionID)
	s.Nil(binding.IntegrationID)
	s.Equal("test", binding.Metadata["origin"])
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionRejectsExternalBindingWithoutNamespace() {
	ctx, h := s.newAgentSessionFixture()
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

	session, createErr := h.service.CreateAgentSession(ctx, params)
	s.Nil(session)
	s.ErrorIs(createErr, errs.ErrInvalidInput)
	agentSessionCount, agentSessionCountErr := h.tdb.Client(ctx).AgentSession.Query().Count(ctx)
	s.Require().NoError(agentSessionCountErr)

	s.Zero(agentSessionCount)
	agentSessionBindingCount, agentSessionBindingCountErr := h.tdb.Client(ctx).AgentSessionBinding.Query().Count(ctx)
	s.Require().NoError(agentSessionBindingCountErr)

	s.Zero(agentSessionBindingCount)
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionRejectsIntegrationProviderMismatchAtomically() {
	ctx, h := s.newAgentSessionFixture()
	intg := createTestIntegration(ctx, s.Require(), h.tdb, "org-1")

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

	session, createErr := h.service.CreateAgentSession(ctx, params)
	s.Nil(session)
	s.ErrorIs(createErr, errs.ErrInvalidInput)
	agentSessionCount, agentSessionCountErr := h.tdb.Client(ctx).AgentSession.Query().Count(ctx)
	s.Require().NoError(agentSessionCountErr)

	s.Zero(agentSessionCount)
	agentSessionBindingCount, agentSessionBindingCountErr := h.tdb.Client(ctx).AgentSessionBinding.Query().Count(ctx)
	s.Require().NoError(agentSessionBindingCountErr)

	s.Zero(agentSessionBindingCount)
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionRollsBackWhenJobInsertFails() {
	ctx, h := s.newAgentSessionFixture()
	client := h.tdb.Client(ctx)

	insertJobErr := errors.New("job insert failed")
	h.jobs.EXPECT().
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
	session, createErr := h.service.CreateAgentSession(ctx, params)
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
	ctx, h := s.newAgentSessionFixture()
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{
		Foo: "bar",
	})

	initialTurn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID: 201,
		status:     at.StatusQueued,
	})

	validParams := &rez.RequestAiAgentTurnParams{
		Input: &rez.AiAgentTurnInput{
			Message: ai.NewUserTextMessage("follow up"),
		},
	}

	turn, requestErr := h.service.RequestAgentTurn(ctx, session.ID, validParams)
	s.Nil(turn)
	s.ErrorIs(requestErr, errs.ErrConflict)
	s.ErrorIs(requestErr, errs.ErrAgentSessionBusy, "an active turn is temporary")

	setInitialCompleted := h.tdb.Client(ctx).AgentTurn.UpdateOneID(initialTurn.ID).
		SetStatus(at.StatusCompleted).
		SetFinishReason(string(aix.AgentFinishReasonStop)).
		SetFinishedAt(time.Now().UTC())
	s.Require().NoError(setInitialCompleted.Exec(ctx))

	turn, requestErr = h.service.RequestAgentTurn(ctx, session.ID, nil)
	s.Nil(turn)
	s.ErrorIs(requestErr, errs.ErrInvalidInput)

	emptyParams := &rez.RequestAiAgentTurnParams{
		Input: &rez.AiAgentTurnInput{
			Resume: &aix.ToolResume{},
		},
	}
	turn, requestErr = h.service.RequestAgentTurn(ctx, session.ID, emptyParams)
	s.Nil(turn)
	s.ErrorIs(requestErr, errs.ErrInvalidInput)

	h.jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, (*river.InsertOpts)(nil)).
		Return(makeJobInsertResult(202), nil).
		Once()

	turn, requestErr = h.service.RequestAgentTurn(ctx, session.ID, validParams)
	s.Require().NoError(requestErr)
	s.Require().NotNil(turn)
	s.Equal(at.StatusQueued, turn.Status)
	s.Equal(2, turn.Sequence)
	s.Equal(int64(202), turn.RiverJobID)
	s.Equal(initialTurn.AgentSessionID, turn.AgentSessionID)
	s.Require().NotNil(turn.InputMessageID)

	inputMsg, inputMsgErr := h.tdb.Client(ctx).AgentTurn.QueryInputMessage(turn).Only(ctx)
	s.Require().NoError(inputMsgErr)
	s.Equal(agentmessage.RoleUser, inputMsg.Role)
	s.Equal("follow up", rezai.GenkitMessage(inputMsg).Text())
}

func (s *AiAgentSessionServiceSuite) requestBoundTurn(ctx context.Context, h *agentSessionFixture, sessionID uuid.UUID, ref rez.ProviderResourceRef) (*ent.AgentTurn, error) {
	params := &rez.RequestAiAgentTurnParams{
		Input:               &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("replayed")},
		ProviderResourceRef: &ref,
	}
	return h.service.RequestAgentTurn(ctx, sessionID, params)
}

func (s *AiAgentSessionServiceSuite) countSessionTurns(ctx context.Context, h *agentSessionFixture, sessionID uuid.UUID) int {
	queryTurns := h.tdb.Client(ctx).AgentTurn.Query().
		Where(at.AgentSessionID(sessionID))
	count, countErr := queryTurns.Count(ctx)
	s.Require().NoError(countErr)
	return count
}

func (s *AiAgentSessionServiceSuite) turnInputText(ctx context.Context, h *agentSessionFixture, turn *ent.AgentTurn) string {
	inputMessage, inputErr := h.tdb.Client(ctx).AgentTurn.QueryInputMessage(turn).Only(ctx)
	s.Require().NoError(inputErr)
	return rezai.GenkitMessage(inputMessage).Text()
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionBindsFirstTurn() {
	ctx, h := s.newAgentSessionFixture()
	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(makeJobInsertResult(401), nil).
		Once()

	threadRef := rez.ProviderResourceRef{Provider: "rezible", ResourceRef: uuid.NewString()}
	messageRef := rez.ProviderResourceRef{Provider: "rezible", ResourceRef: uuid.NewString()}
	params := rez.CreateAiAgentSessionParams{
		AgentName:          "test-agent",
		Input:              testAgentInput{Foo: "bar"},
		Bindings:           []rez.AiAgentSessionBindingParams{{ProviderResourceRef: threadRef}},
		InitialTurnBinding: &rez.AiAgentSessionBindingParams{ProviderResourceRef: messageRef},
	}
	session, createErr := h.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)

	firstTurn, firstTurnErr := h.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(firstTurnErr)
	firstBinding, firstBindingErr := h.service.LookupAgentSessionBinding(ctx, asb.ProviderResourceRef(messageRef.ResourceRef))
	s.Require().NoError(firstBindingErr)
	s.Equal(session.ID, firstBinding.AgentSessionID)
	s.Require().NotNil(firstBinding.AgentTurnID)
	s.Equal(firstTurn.ID, *firstBinding.AgentTurnID)

	threadPreds := []predicate.AgentSessionBinding{
		asb.AgentSessionID(session.ID),
		asb.AgentTurnIDIsNil(),
	}
	threadBinding, threadErr := h.service.LookupAgentSessionBinding(ctx, threadPreds...)
	s.Require().NoError(threadErr, "the session binding is found beside the turn binding")
	s.Equal(threadRef.ResourceRef, threadBinding.ProviderResourceRef)

	replayed, replayErr := s.requestBoundTurn(ctx, h, session.ID, messageRef)
	s.Require().NoError(replayErr)
	s.Equal(firstTurn.ID, replayed.ID, "a replay of the starting message returns the first turn")
	s.Nil(replayed.InputMessageID, "a replay does not give the first turn its input")
	s.Equal(1, s.countSessionTurns(ctx, h, session.ID))

	threadTurn, threadTurnErr := s.requestBoundTurn(ctx, h, session.ID, threadRef)
	s.Nil(threadTurn)
	s.ErrorIs(threadTurnErr, errs.ErrConflict, "a turn cannot take the session's own binding")
	s.NotErrorIs(threadTurnErr, errs.ErrAgentSessionBusy)
}

func (s *AiAgentSessionServiceSuite) TestCreateAgentSessionConflictKeepsCallerTransaction() {
	ctx, h := s.newAgentSessionFixture()
	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(makeJobInsertResult(441), nil).
		Times(2)

	messageRef := rez.ProviderResourceRef{Provider: "rezible", ResourceRef: uuid.NewString()}
	params := rez.CreateAiAgentSessionParams{
		AgentName:          "test-agent",
		Input:              testAgentInput{Foo: "bar"},
		InitialTurnBinding: &rez.AiAgentSessionBindingParams{ProviderResourceRef: messageRef},
	}
	_, createErr := h.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)

	txErr := h.tdb.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		duplicate, duplicateErr := h.service.CreateAgentSession(ctx, params)
		s.Nil(duplicate)
		s.ErrorIs(duplicateErr, errs.ErrConflict, "a duplicate start is a conflict")
		_, queryErr := tx.AgentSession.Query().Count(ctx)
		s.Require().NoError(queryErr, "the caller's transaction is still usable after the conflict")
		return nil
	})
	s.Require().NoError(txErr)
}

func (s *AiAgentSessionServiceSuite) TestWorkerFailsFirstTurnWhoseInputCannotBeMade() {
	ctx, h := s.newAgentSessionFixture()
	catalogue := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, catalogue, nil)
	s.Require().NoError(workerErr)
	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(makeJobInsertResult(461), nil).
		Once()

	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input:     testAgentInput{Foo: "bar"},
	}
	session, createErr := h.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)
	firstTurn, firstTurnErr := h.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(firstTurnErr)

	catalogue.EXPECT().
		MakeInitialTurnInput(mock.Anything, mock.Anything).
		Return(nil, errors.New("agent not found")).
		Once()

	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(firstTurn, 1)))

	failed, failedErr := h.service.GetAgentTurn(ctx, firstTurn.ID)
	s.Require().NoError(failedErr)
	s.Equal(at.StatusFailed, failed.Status, "the first attempt fails the turn")
	s.Require().NotNil(failed.Error)
	s.Contains(*failed.Error, "agent not found")
	s.Nil(failed.InputMessageID)
}

func (s *AiAgentSessionServiceSuite) TestWorkerSavesSessionInputForFirstTurn() {
	ctx, h := s.newAgentSessionFixture()
	catalogue := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, catalogue, nil)
	s.Require().NoError(workerErr)
	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(makeJobInsertResult(451), nil).
		Once()

	params := rez.CreateAiAgentSessionParams{
		AgentName: "test-agent",
		Input:     testAgentInput{Foo: "bar"},
	}
	session, createErr := h.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr)
	firstTurn, firstTurnErr := h.service.GetLatestTurnForSession(ctx, session.ID)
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
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()

	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(firstTurn, 1)))

	saved, savedErr := h.service.GetAgentTurn(ctx, firstTurn.ID)
	s.Require().NoError(savedErr)
	s.Equal(at.StatusCompleted, saved.Status)
	s.Require().NotNil(saved.InputMessageID, "the session's input is saved as the turn's input message")
	s.Equal("prepared", s.turnInputText(ctx, h, saved))
}

func (s *AiAgentSessionServiceSuite) TestRequestAgentTurnBindsProviderResource() {
	ctx, h := s.newAgentSessionFixture()
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{Foo: "bar"})
	otherSession := s.createAgentSession(ctx, h.tdb, testAgentInput{Foo: "baz"})
	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(makeJobInsertResult(421), nil).
		Times(2)

	messageRef := rez.ProviderResourceRef{Provider: "rezible", ResourceRef: "message:" + uuid.NewString()}
	bound, boundErr := s.requestBoundTurn(ctx, h, session.ID, messageRef)
	s.Require().NoError(boundErr)
	repeated, repeatErr := s.requestBoundTurn(ctx, h, session.ID, messageRef)
	s.Require().NoError(repeatErr)
	s.Equal(bound.ID, repeated.ID, "a repeat in the session returns the one turn")
	s.Equal(1, s.countSessionTurns(ctx, h, session.ID))

	otherTurn, otherErr := s.requestBoundTurn(ctx, h, otherSession.ID, messageRef)
	s.Nil(otherTurn)
	s.ErrorIs(otherErr, errs.ErrConflict, "another session cannot take a bound resource")
	s.NotErrorIs(otherErr, errs.ErrAgentSessionBusy)
	s.NotContains(otherErr.Error(), session.ID.String())
	s.Zero(s.countSessionTurns(ctx, h, otherSession.ID))

	otherTenantCtx, _ := s.SetupTestDatabase()
	foreignTurn, foreignErr := s.requestBoundTurn(otherTenantCtx, h, session.ID, messageRef)
	s.Nil(foreignTurn)
	s.True(ent.IsNotFound(foreignErr), "another tenant cannot request in the session: %v", foreignErr)

	otherTenantSession := s.createAgentSession(otherTenantCtx, h.tdb, testAgentInput{Foo: "qux"})
	tenantTurn, tenantErr := s.requestBoundTurn(otherTenantCtx, h, otherTenantSession.ID, messageRef)
	s.Require().NoError(tenantErr, "resource bindings are unique within a tenant")
	s.NotEqual(bound.ID, tenantTurn.ID)
}

func (s *AiAgentSessionServiceSuite) TestWorkerPersistsSuccessfulResultAndPublishesEvent() {
	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{
		Foo: "bar",
	})

	initialTurn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID:   501,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	s.Require().NotNil(initialTurn)
	initialReply := ai.NewModelTextMessage("ready")
	s.createAgentMessage(ctx, h.tdb, session, initialTurn, initialReply)

	followUpInput := ai.NewUserTextMessage("baz")
	followUp := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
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
	createAgentArtifact := h.tdb.Client(ctx).AgentArtifact.Create().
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

	h.msgs.EXPECT().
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

	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(followUp, 1)))

	queryTurn := h.tdb.Client(ctx).AgentTurn.Query().
		Where(at.ID(followUp.ID)).
		WithMessages().
		WithArtifacts()
	turn, queryTurnErr := queryTurn.Only(ctx)
	s.Require().NoError(queryTurnErr)
	s.Equal(at.StatusCompleted, turn.Status)
	s.Nil(turn.Error)
	s.Equal(string(aix.AgentFinishReasonStop), turn.FinishReason)
	s.NotNil(turn.FinishedAt)

	queryTurnMessages := h.tdb.Client(ctx).AgentTurn.QueryMessages(turn).Order(agentmessage.BySequence())
	turnMsgs, queryMsgsErr := queryTurnMessages.All(ctx)
	s.Require().NoError(queryMsgsErr)
	s.Require().Len(turnMsgs, 2)
	s.Equal("baz", rezai.GenkitMessage(turnMsgs[0]).Text())
	s.Equal("done", rezai.GenkitMessage(turnMsgs[1]).Text())
	s.Equal(3, turnMsgs[0].Sequence)
	s.Equal(4, turnMsgs[1].Sequence)

	updatedArtifact, artifactErr := h.tdb.Client(ctx).AgentSession.QueryArtifacts(session).Only(ctx)
	s.Require().NoError(artifactErr)
	s.Equal(followUp.ID, *updatedArtifact.LastAgentTurnID)
	s.Equal("new", updatedArtifact.Metadata["version"])
	s.Require().Len(updatedArtifact.Parts, 1)
	s.Equal("new report", updatedArtifact.Parts[0].Text)
}

func (s *AiAgentSessionServiceSuite) TestWorkerFailsTurnWhenAgentReturnsNilResult() {
	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})

	_ = s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID:   551,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	turn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID: 552,
		status:     at.StatusQueued,
	})

	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(nil, nil).
		Times(3)

	for attempt := 1; attempt <= 3; attempt++ {
		workErr := worker.Work(ctx, makeAgentTurnJob(turn, attempt))
		s.Require().ErrorContains(workErr, "agent returned no result")
		persisted, persistedErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
		s.Require().NoError(persistedErr)
		if attempt < 3 {
			s.Equal(at.StatusQueued, persisted.Status)
			s.Nil(persisted.FinishedAt)
		}
	}

	turn, turnErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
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

	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	// A session has one active turn, so each outcome has its own session.
	queueTurn := func(riverJobID int64) (*ent.AgentSession, *ent.AgentTurn) {
		session := s.createAgentSession(ctx, h.tdb, testAgentInput{})
		_ = s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
			riverJobID:   riverJobID,
			status:       at.StatusCompleted,
			finishReason: string(aix.AgentFinishReasonStop),
		})
		return session, s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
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
		Run(reportTurnUsage("test/span-model", 100, 60, 20, 2)).
		Return(&rez.AiAgentInvocationResult{Response: reply, FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(completed, 1)))

	modelErr := errors.New("model unavailable")
	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.MatchedBy(func(params rez.InvokeAiAgentTurnParams) bool {
			return params.Turn.ID == failed.ID
		})).
		Return(nil, modelErr).
		Once()
	s.Require().ErrorIs(worker.Work(ctx, makeAgentTurnJob(failed, 3)), modelErr)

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
func reportTurnUsage(model string, inputTokens, cachedInputTokens, outputTokens, reads int) func(context.Context, rez.InvokeAiAgentTurnParams) {
	return func(ctx context.Context, _ rez.InvokeAiAgentTurnParams) {
		rezai.AddModelUsage(ctx, model, inputTokens, cachedInputTokens, outputTokens)
		for range reads {
			rezai.AddRead(ctx)
		}
	}
}

func (s *AiAgentSessionServiceSuite) requireTurnUsage(ctx context.Context, tdb rez.Database, turnID uuid.UUID, model string, inputTokens, cachedInputTokens, outputTokens int) {
	turn, turnErr := tdb.Client(ctx).AgentTurn.Get(ctx, turnID)
	s.Require().NoError(turnErr)
	s.Equal(model, turn.Model, "model")
	s.Equal(inputTokens, turn.InputTokens, "input tokens")
	s.Equal(cachedInputTokens, turn.CachedInputTokens, "cached input tokens")
	s.Equal(outputTokens, turn.OutputTokens, "output tokens")
}

func (s *AiAgentSessionServiceSuite) TestWorkerAddsUsageAcrossAttempts() {
	ctx, h := s.newAgentSessionFixture()
	f := s.newFailedTurnFixture(ctx, h, 1001)

	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(reportTurnUsage("test/first", 100, 60, 10, 0)).
		Return(nil, errors.New("model unavailable")).
		Once()
	s.Require().Error(f.worker.Work(ctx, makeAgentTurnJob(f.turn, 1)))
	s.requireTurnUsage(ctx, h.tdb, f.turn.ID, "test/first", 100, 60, 10)

	reply := ai.NewModelTextMessage("done")
	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(reportTurnUsage("test/second", 200, 120, 20, 0)).
		Return(&rez.AiAgentInvocationResult{Response: reply, FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(f.worker.Work(ctx, makeAgentTurnJob(f.turn, 2)))
	s.requireTurnUsage(ctx, h.tdb, f.turn.ID, "test/second", 300, 180, 30)
}

func (s *AiAgentSessionServiceSuite) TestRetriedTurnKeepsEarlierUsage() {
	ctx, h := s.newAgentSessionFixture()
	f := s.newFailedTurnFixture(ctx, h, 1011)

	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(reportTurnUsage("test/model", 100, 60, 10, 0)).
		Return(nil, errors.New("model unavailable")).
		Once()
	s.Require().Error(f.worker.Work(ctx, makeAgentTurnJob(f.turn, 3)))

	h.jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(makeJobInsertResult(1013), nil).
		Once()
	retried, retryErr := h.service.RetryAgentTurn(ctx, f.turn.ID)
	s.Require().NoError(retryErr)
	s.Equal(100, retried.InputTokens, "a retry keeps what the turn has cost")
	s.Equal(60, retried.CachedInputTokens)

	reply := ai.NewModelTextMessage("done")
	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(ctx context.Context, _ rez.InvokeAiAgentTurnParams) {
			rezai.AddModelUsage(ctx, "test/model", 50, 30, 5)
		}).
		Return(&rez.AiAgentInvocationResult{Response: reply, FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(f.worker.Work(ctx, makeAgentTurnJob(retried, 1)))
	s.requireTurnUsage(ctx, h.tdb, f.turn.ID, "test/model", 150, 90, 15)
	finished, finishedErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, f.turn.ID)
	s.Require().NoError(finishedErr)
	s.Equal(2, finished.ModelCalls, "model calls add across attempts")
	s.Equal(100, finished.PeakInputTokens, "the peak is the largest call of any attempt")
}

func (s *AiAgentSessionServiceSuite) TestTurnAbortedDuringAttemptKeepsItsUsage() {
	ctx, h := s.newAgentSessionFixture()
	f := s.newFailedTurnFixture(ctx, h, 1021)

	h.jobs.EXPECT().
		Cancel(mock.Anything, f.turn.RiverJobID).
		Return(nil).
		Once()
	reply := ai.NewModelTextMessage("done")
	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(ctx context.Context, params rez.InvokeAiAgentTurnParams) {
			reportTurnUsage("test/model", 100, 60, 10, 1)(ctx, params)
			_, abortErr := h.service.AbortAgentTurn(ctx, f.turn.ID)
			s.Require().NoError(abortErr)
		}).
		Return(&rez.AiAgentInvocationResult{Response: reply, FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()

	workErr := f.worker.Work(ctx, makeAgentTurnJob(f.turn, 1))
	s.Require().ErrorIs(workErr, &river.JobCancelError{})

	aborted, abortedErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, f.turn.ID)
	s.Require().NoError(abortedErr)
	s.Equal(at.StatusAborted, aborted.Status)
	s.requireTurnUsage(ctx, h.tdb, f.turn.ID, "test/model", 100, 60, 10)
}

func (s *AiAgentSessionServiceSuite) TestWorkerDoesNotMutateConcurrentRunningDelivery() {
	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})

	_ = s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID:   601,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})

	turn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID: 602,
		status:     at.StatusRunning,
		startedAt:  new(time.Now().UTC().Add(-time.Minute)),
	})

	workErr := worker.Work(ctx, makeAgentTurnJob(turn, 2))
	s.Require().ErrorIs(workErr, errAgentTurnAlreadyRunning)

	var turnErr error
	turn, turnErr = h.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
	s.Require().NoError(turnErr)
	s.Equal(at.StatusRunning, turn.Status)
	s.Nil(turn.Error)
	s.Nil(turn.FinishedAt)
	s.Empty(runtime.Calls)
	s.Empty(h.msgs.Calls)
}

func (s *AiAgentSessionServiceSuite) TestAbortAgentTurnIsIdempotent() {
	ctx, h := s.newAgentSessionFixture()
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})
	turn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID: 701,
		status:     at.StatusQueued,
	})

	h.jobs.EXPECT().
		Cancel(mock.Anything, int64(701)).
		Return(nil).
		Once()

	aborted, abortErr := h.service.AbortAgentTurn(ctx, turn.ID)
	s.Require().NoError(abortErr)
	s.Equal(at.StatusAborted, aborted.Status)
	s.Equal(string(aix.AgentFinishReasonAborted), aborted.FinishReason)
	s.Nil(aborted.Error)
	s.NotNil(aborted.FinishedAt)

	abortedAgain, abortAgainErr := h.service.AbortAgentTurn(ctx, turn.ID)
	s.Require().NoError(abortAgainErr)
	s.Equal(aborted.ID, abortedAgain.ID)
	s.Equal(at.StatusAborted, abortedAgain.Status)
}

func (s *AiAgentSessionServiceSuite) TestRetryAgentTurnRefusesALearningExtractionTurn() {
	ctx, h := s.newAgentSessionFixture()
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})
	h.tdb.Client(ctx).AgentSession.UpdateOne(session).SetAgentName(rezai.LearningExtractorAgentName).ExecX(ctx)
	failed := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID:   811,
		status:       at.StatusFailed,
		error:        fmt.Errorf("failed"),
		finishReason: string(aix.AgentFinishReasonFailed),
	})

	_, retryErr := h.service.RetryAgentTurn(ctx, failed.ID)
	s.Require().ErrorIs(retryErr, errs.ErrConflict, "an extraction run decides once for its evidence")
}

func (s *AiAgentSessionServiceSuite) TestRetryAgentTurnRequeuesSameTurnAndClearsTerminalState() {
	ctx, h := s.newAgentSessionFixture()
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})

	root := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID:   801,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	s.Require().NotNil(root)

	inputMsg := ai.NewUserTextMessage("retry me")

	turn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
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
	h.jobs.EXPECT().
		Insert(mock.Anything, args, mock.Anything).
		Return(makeJobInsertResult(803), nil).
		Once()

	msgsBefore, msgsBeforeErr := h.tdb.Client(ctx).AgentTurn.QueryMessages(turn).Count(ctx)
	s.Require().NoError(msgsBeforeErr)

	retried, retryErr := h.service.RetryAgentTurn(ctx, turn.ID)
	s.Require().NoError(retryErr)
	s.Equal(turn.ID, retried.ID)
	s.Equal(at.StatusQueued, retried.Status)
	s.Equal(int64(803), retried.RiverJobID)
	s.Nil(retried.Error)
	s.Nil(retried.StartedAt)
	s.Nil(retried.FinishedAt)
	s.Empty(retried.FinishReason)

	msgsAfter, msgsAfterErr := h.tdb.Client(ctx).AgentTurn.QueryMessages(retried).Count(ctx)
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

func (s *AiAgentSessionServiceSuite) newFailedTurnFixture(ctx context.Context, h *agentSessionFixture, jobID int64) *failedTurnFixture {
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})
	root := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID:   jobID,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	rootReply := ai.NewModelTextMessage("ready")
	s.createAgentMessage(ctx, h.tdb, session, root, rootReply)

	input := ai.NewUserTextMessage("check the service")
	turn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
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

func (s *AiAgentSessionServiceSuite) turnMessageTexts(ctx context.Context, tdb rez.Database, turn *ent.AgentTurn) []string {
	queryMessages := tdb.Client(ctx).AgentTurn.QueryMessages(turn).Order(agentmessage.BySequence())
	msgs, queryErr := queryMessages.All(ctx)
	s.Require().NoError(queryErr)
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
	ctx, h := s.newAgentSessionFixture()
	f := s.newFailedTurnFixture(ctx, h, 901)
	f.failAfterTool(s)

	// The last attempt fails the turn; its committed messages stay recorded against it.
	workErr := f.worker.Work(ctx, makeAgentTurnJob(f.turn, 3))
	s.Require().ErrorContains(workErr, "model unavailable")
	failed, failedErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, f.turn.ID)
	s.Require().NoError(failedErr)
	s.Equal(at.StatusFailed, failed.Status)
	s.Equal(
		[]string{"user:check the service", "model:request:check-1", "tool:response:check-1"},
		s.turnMessageTexts(ctx, h.tdb, failed),
	)

	// A later turn's history is the completed turns only.
	next := s.createAgentTurn(ctx, h.tdb, f.session, agentTurnSeed{
		riverJobID: 911,
		status:     at.StatusQueued,
		input:      &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("next")},
	})
	nextReply := ai.NewModelTextMessage("done")
	completed := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: append(append([]*ai.Message{}, f.history...), ai.NewUserTextMessage("next"), nextReply),
		},
		Response:     nextReply,
		FinishReason: aix.AgentFinishReasonStop,
	}
	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params rez.InvokeAiAgentTurnParams) {
			s.Require().Len(params.State.Messages, 2, "history excludes the failed turn")
			s.Equal("test", params.State.Messages[0].Text())
			s.Equal("ready", params.State.Messages[1].Text())
		}).
		Return(completed, nil).
		Once()
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(f.worker.Work(ctx, makeAgentTurnJob(next, 1)))
}

func (s *AiAgentSessionServiceSuite) TestRetryResumesFromCommittedMessages() {
	ctx, h := s.newAgentSessionFixture()
	f := s.newFailedTurnFixture(ctx, h, 921)
	f.failAfterTool(s)

	workErr := f.worker.Work(ctx, makeAgentTurnJob(f.turn, 1))
	s.Require().ErrorContains(workErr, "model unavailable")
	queued, queuedErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, f.turn.ID)
	s.Require().NoError(queuedErr)
	s.Equal(at.StatusQueued, queued.Status)

	// River's retry continues from the committed messages instead of the input.
	h.msgs.EXPECT().PublishLive(mock.Anything, mock.Anything).
		Run(func(ctx context.Context, value any) {
			event := value.(rezai.EventOnAgentTurnChunk)
			turn, lookupErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, event.AgentTurnId)
			s.Require().NoError(lookupErr)
			s.Require().NotNil(event.StartedAt)
			s.Equal(turn.StartedAt, event.StartedAt, "chunk identifies the persisted attempt")
		}).Return(nil).Once()
	reply := ai.NewModelTextMessage("The service is healthy")
	committed := []*ai.Message{f.input, f.toolCall, f.toolResp}
	completed := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: append(append(append([]*ai.Message{}, f.history...), committed...), reply),
		},
		Response:     reply,
		FinishReason: aix.AgentFinishReasonStop,
	}
	f.runtime.EXPECT().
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
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(f.worker.Work(ctx, makeAgentTurnJob(queued, 2)))

	turn, turnErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, f.turn.ID)
	s.Require().NoError(turnErr)
	s.Equal(at.StatusCompleted, turn.Status)
	s.Equal(
		[]string{
			"user:check the service",
			"model:request:check-1",
			"tool:response:check-1",
			"model:The service is healthy",
		},
		s.turnMessageTexts(ctx, h.tdb, turn),
	)
}

func (s *AiAgentSessionServiceSuite) TestToolIterationLimitIsNotRetriedAutomatically() {
	ctx, h := s.newAgentSessionFixture()
	f := s.newFailedTurnFixture(ctx, h, 941)

	limited := &rez.AiAgentInvocationResult{
		State: rez.AiAgentTurnState{
			Messages: append(append([]*ai.Message{}, f.history...), f.input, f.toolCall, f.toolResp),
		},
		FinishReason: aix.AgentFinishReasonFailed,
		Error:        status.Errorf(ai.ErrMaxTurnsExceeded, "exceeded maximum tool call iterations (%d)", 1),
	}
	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(limited, nil).
		Once()

	workErr := f.worker.Work(ctx, makeAgentTurnJob(f.turn, 1))
	var cancelErr *river.JobCancelError
	s.Require().ErrorAs(workErr, &cancelErr, "River must not retry the iteration limit")

	turn, turnErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, f.turn.ID)
	s.Require().NoError(turnErr)
	s.Equal(at.StatusFailed, turn.Status)
	s.Equal(string(aix.AgentFinishReasonFailed), turn.FinishReason)
	s.Require().NotNil(turn.Error)
	s.NotNil(turn.FinishedAt)
}

func (s *AiAgentSessionServiceSuite) TestTurnEndFailsUnfinishedProviderReads() {
	ctx, h := s.newAgentSessionFixture()
	createService := h.tdb.Client(ctx).KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service")
	service, serviceErr := createService.Save(ctx)
	s.Require().NoError(serviceErr)
	integrationID := createTestIntegration(ctx, s.Require(), h.tdb, "installation-1").ID
	createRead := func(turn *ent.AgentTurn, status provread.Status) *ent.ProviderRead {
		create := h.tdb.Client(ctx).ProviderRead.Create().
			SetAgentSessionID(turn.AgentSessionID).
			SetAgentTurnID(turn.ID).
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
		saved, getErr := h.tdb.Client(ctx).ProviderRead.Get(ctx, read.ID)
		s.Require().NoError(getErr)
		s.Equal(status, saved.Status)
		if status == provread.StatusFailed {
			s.Require().NotNil(saved.Error)
			s.Equal(unfinishedProviderReadError, *saved.Error)
			s.Require().NotNil(saved.FinishedAt)
			s.Require().NotNil(turn.FinishedAt)
			s.WithinDuration(*turn.FinishedAt, *saved.FinishedAt, time.Millisecond, "the read ends when its turn did")
		}
	}

	// A turn cut off by the tool iteration limit fails the reads it left running and keeps those that finished.
	f := s.newFailedTurnFixture(ctx, h, 961)
	limitedRunning := createRead(f.turn, provread.StatusRunning)
	limitedSucceeded := createRead(f.turn, provread.StatusSucceeded)
	limited := &rez.AiAgentInvocationResult{
		FinishReason: aix.AgentFinishReasonFailed,
		Error:        status.Errorf(ai.ErrMaxTurnsExceeded, "exceeded maximum tool call iterations (%d)", 1),
	}
	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(limited, nil).
		Once()
	s.Require().Error(f.worker.Work(ctx, makeAgentTurnJob(f.turn, 1)))
	limitedTurn, limitedTurnErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, f.turn.ID)
	s.Require().NoError(limitedTurnErr)
	s.Require().Equal(at.StatusFailed, limitedTurn.Status)
	requireReadStatus(limitedRunning, provread.StatusFailed, limitedTurn)
	requireReadStatus(limitedSucceeded, provread.StatusSucceeded, limitedTurn)

	// An aborted turn fails the reads it left running.
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})
	abortedTurn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID: 971,
		status:     at.StatusRunning,
		startedAt:  new(time.Now().UTC()),
	})
	abortedRunning := createRead(abortedTurn, provread.StatusRunning)
	h.jobs.EXPECT().
		Cancel(mock.Anything, int64(971)).
		Return(nil).
		Once()
	aborted, abortErr := h.service.AbortAgentTurn(ctx, abortedTurn.ID)
	s.Require().NoError(abortErr)
	requireReadStatus(abortedRunning, provread.StatusFailed, aborted)
}

func (s *AiAgentSessionServiceSuite) TestRetryingOlderTurnKeepsSequencesAndHistoryOrder() {
	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})
	for _, jobID := range []int64{1001, 1002, 1003, 1004} {
		h.jobs.EXPECT().
			Insert(mock.Anything, mock.Anything, mock.Anything).
			Return(makeJobInsertResult(jobID), nil).
			Once()
	}
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Times(3)

	request := func(text string) *ent.AgentTurn {
		input := &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage(text)}
		turn, requestErr := h.service.RequestAgentTurn(ctx, session.ID, &rez.RequestAiAgentTurnParams{Input: input})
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
	s.Require().Error(worker.Work(ctx, makeAgentTurnJob(turnA, 3)))

	// Turn B completes without A's messages.
	turnB := request("b")
	invoke([]string{}, completed(inputB, replyB))
	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(turnB, 1)))

	// A person retries A; it resumes from its step (its history is earlier turns only) and its output is
	// re-sequenced after B's messages.
	retriedA, retryErr := h.service.RetryAgentTurn(ctx, turnA.ID)
	s.Require().NoError(retryErr)
	invoke([]string{"a", "a step"}, completed(inputA, stepA, replyA))
	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(retriedA, 1)))

	// A new turn gets a free input sequence and its history keeps each turn's messages together.
	turnC := request("c")
	invoke([]string{"a", "a step", "a reply", "b", "b reply"}, completed(inputA, stepA, replyA, inputB, replyB, ai.NewUserTextMessage("c"), ai.NewModelTextMessage("c reply")))
	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(turnC, 1)))

	s.Equal([]string{"user:a", "model:a step", "model:a reply"}, s.turnMessageTexts(ctx, h.tdb, turnA))
	s.Equal([]string{"user:b", "model:b reply"}, s.turnMessageTexts(ctx, h.tdb, turnB))
	s.Equal([]string{"user:c", "model:c reply"}, s.turnMessageTexts(ctx, h.tdb, turnC))

	// The session's message list keeps each turn's messages together too.
	listParams := rez.ListAiAgentMessagesParams{
		ListParams: ent.ListParams{Page: 1, PageSize: 50},
		Predicates: []predicate.AgentMessage{agentmessage.AgentSessionID(session.ID)},
	}
	listed, listErr := h.service.ListAgentMessages(ctx, listParams)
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
	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	session := s.createAgentSession(ctx, h.tdb, testAgentInput{})

	large := func(ref string) map[string]any {
		return map[string]any{"provider_read_ref": ref, "lines": strings.Repeat("upstream timeout ", 100)}
	}
	root := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID:   931,
		status:       at.StatusCompleted,
		finishReason: string(aix.AgentFinishReasonStop),
	})
	s.createAgentMessage(ctx, h.tdb, session, root, ai.NewModelMessage(
		ai.NewToolRequestPart(&ai.ToolRequest{Name: "search_logs", Ref: "logs-1"}),
		ai.NewToolRequestPart(&ai.ToolRequest{Name: "list_services", Ref: "find-1"}),
	))
	rootResults := s.createAgentMessage(ctx, h.tdb, session, root, ai.NewMessage(ai.RoleTool, nil,
		ai.NewToolResponsePart(&ai.ToolResponse{Name: "search_logs", Ref: "logs-1", Output: large("read-1")}),
		ai.NewToolResponsePart(&ai.ToolResponse{Name: "list_services", Ref: "find-1", Output: map[string]any{"text": "entity s-1 payments-api"}}),
	))

	// The queued turn's earlier attempt committed a large result of its own.
	turn := s.createAgentTurn(ctx, h.tdb, session, agentTurnSeed{
		riverJobID: 932,
		status:     at.StatusQueued,
		input:      &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("check again")},
	})
	s.createAgentMessage(ctx, h.tdb, session, turn, ai.NewModelMessage(ai.NewToolRequestPart(&ai.ToolRequest{Name: "search_logs", Ref: "logs-2"})))
	s.createAgentMessage(ctx, h.tdb, session, turn, ai.NewMessage(ai.RoleTool, nil,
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
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(turn, 2)))

	stored, storedErr := h.tdb.Client(ctx).AgentMessage.Get(ctx, rootResults.ID)
	s.Require().NoError(storedErr)
	s.Equal(large("read-1"), rezai.GenkitMessage(stored).Content[0].ToolResponse.Output, "the earlier turn's stored result is unchanged")
	s.Equal(
		[]string{"user:check again", "model:request:logs-2", "tool:response:logs-2", "model:done"},
		s.turnMessageTexts(ctx, h.tdb, turn),
	)
}

func (s *AiAgentSessionServiceSuite) TestPruneTranscriptsPastRetention() {
	ctx, h := s.newAgentSessionFixture()
	client := h.tdb.Client(ctx)
	cutoff := time.Now().UTC().Add(-agentTranscriptRetention)
	// session creates a session at createdAt with turns finished at the given times, or queued for nil.
	session := func(createdAt time.Time, finishedAt ...*time.Time) (*ent.AgentSession, []*ent.AgentTurn) {
		created := s.createAgentSession(ctx, h.tdb, testAgentInput{Foo: "first prompt"})
		s.Require().NoError(client.AgentSession.UpdateOne(created).SetCreatedAt(createdAt).Exec(ctx))
		var turns []*ent.AgentTurn
		for _, finished := range finishedAt {
			seed := agentTurnSeed{status: at.StatusCompleted, finishedAt: finished}
			if finished == nil {
				seed.status = at.StatusQueued
			}
			turns = append(turns, s.createAgentTurn(ctx, h.tdb, created, seed))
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
	integrationID := createTestIntegration(ctx, s.Require(), h.tdb, "installation-1").ID
	createRead := func(highlight []schematypes.ProviderReadItem) *ent.ProviderRead {
		create := client.ProviderRead.Create().
			SetAgentSessionID(expired.ID).
			SetAgentTurnID(expiredTurn.ID).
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

	s.Require().NoError(h.service.pruneTranscripts(execution.NewSystemContext(ctx), jobs.PruneAgentTranscripts{}))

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

	_, requestErr := h.service.RequestAgentTurn(ctx, expired.ID, &rez.RequestAiAgentTurnParams{
		Input: &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("continue")},
	})
	s.ErrorIs(requestErr, errs.ErrAgentSessionPruned)
	_, retryErr := h.service.RetryAgentTurn(ctx, expiredTurn.ID)
	s.ErrorIs(retryErr, errs.ErrAgentSessionPruned)
}

// recordTurnUsage stores a completed turn of a new session whose attempt started at startedAt and used the
// tokens. Package tests that need the organization's budget used record agentTokenBudget.
func recordTurnUsage(ctx context.Context, require *require.Assertions, tdb rez.Database, startedAt time.Time, inputTokens, cachedInputTokens, outputTokens int) {
	recordAgentTurnUsage(ctx, require, tdb, "test-agent", startedAt, inputTokens, cachedInputTokens, outputTokens)
}

// recordAgentTurnUsage is recordTurnUsage for a session of the named agent.
func recordAgentTurnUsage(ctx context.Context, require *require.Assertions, tdb rez.Database, agentName string, startedAt time.Time, inputTokens, cachedInputTokens, outputTokens int) {
	session, sessionErr := tdb.Client(ctx).AgentSession.Create().SetAgentName(agentName).Save(ctx)
	require.NoError(sessionErr)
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
	require.NoError(createTurn.Exec(ctx))
}

func (s *AiAgentSessionServiceSuite) requireBudgetUsed(ctx context.Context, h *agentSessionFixture, used int, msgAndArgs ...any) {
	budget, budgetErr := h.service.GetAgentTokenBudget(ctx)
	s.Require().NoError(budgetErr)
	s.Equal(used, budget.UsedTokens, msgAndArgs...)
}

func (s *AiAgentSessionServiceSuite) TestAgentTokenBudgetCountsThisMonthsTurnsOfTheOrganization() {
	ctx, h := s.newAgentSessionFixture()
	otherCtx, _ := s.SetupTestDatabase()
	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)

	recordTurnUsage(ctx, s.Require(), h.tdb, now, 1000, 400, 100)
	recordTurnUsage(ctx, s.Require(), h.tdb, monthStart.Add(-time.Hour), 5000, 0, 500)
	recordTurnUsage(otherCtx, s.Require(), h.tdb, now, 7000, 0, 700)

	budget, budgetErr := h.service.GetAgentTokenBudget(ctx)
	s.Require().NoError(budgetErr)
	s.Equal(1100, budget.UsedTokens, "input, cached part included, and output of this month's turns")
	s.Equal(monthStart, budget.PeriodStart)
	s.Equal(monthStart.AddDate(0, 1, 0), budget.ResetsAt)
	s.False(rezai.TokenBudgetExhausted(*budget))
}

func (s *AiAgentSessionServiceSuite) TestAgentWorkIsRefusedAtTheBudget() {
	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)

	earlier := s.createAgentSession(ctx, h.tdb, testAgentInput{})
	firstTurn := s.createAgentTurn(ctx, h.tdb, earlier, agentTurnSeed{riverJobID: 3001, status: at.StatusQueued})
	answered := s.createAgentSession(ctx, h.tdb, testAgentInput{})
	s.createAgentTurn(ctx, h.tdb, answered, agentTurnSeed{status: at.StatusCompleted, finishReason: string(aix.AgentFinishReasonStop)})
	failedSession := s.createAgentSession(ctx, h.tdb, testAgentInput{})
	failed := s.createAgentTurn(ctx, h.tdb, failedSession, agentTurnSeed{status: at.StatusFailed, error: errors.New("model unavailable")})
	recordTurnUsage(ctx, s.Require(), h.tdb, time.Now(), agentTokenBudget, 0, 0)

	_, createErr := h.service.CreateAgentSession(ctx, rez.CreateAiAgentSessionParams{AgentName: "test-agent", Input: testAgentInput{}})
	s.ErrorIs(createErr, errs.ErrAgentTokenBudgetUsed)
	s.Equal(errs.CodeConflict, errs.CodeOf(createErr))
	requestParams := &rez.RequestAiAgentTurnParams{Input: &rez.AiAgentTurnInput{Message: ai.NewUserTextMessage("and now?")}}
	_, requestErr := h.service.RequestAgentTurn(ctx, answered.ID, requestParams)
	s.ErrorIs(requestErr, errs.ErrAgentTokenBudgetUsed)
	s.Equal(1, s.countSessionTurns(ctx, h, answered.ID), "a refused request creates no turn")
	_, retryErr := h.service.RetryAgentTurn(ctx, failed.ID)
	s.ErrorIs(retryErr, errs.ErrAgentTokenBudgetUsed)

	// The first turn of a session created under budget runs, and runs again on its own after a failure that can
	// be retried.
	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(nil, errors.New("model unavailable")).
		Once()
	s.Require().Error(worker.Work(ctx, makeAgentTurnJob(firstTurn, 1)))
	requeued, requeuedErr := h.service.GetAgentTurn(ctx, firstTurn.ID)
	s.Require().NoError(requeuedErr)
	s.Equal(at.StatusQueued, requeued.Status)
	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(&rez.AiAgentInvocationResult{Response: ai.NewModelTextMessage("done"), FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(firstTurn, 2)))
	finished, finishedErr := h.service.GetAgentTurn(ctx, firstTurn.ID)
	s.Require().NoError(finishedErr)
	s.Equal(at.StatusCompleted, finished.Status)

	otherCtx, _ := s.SetupTestDatabase()
	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(makeJobInsertResult(3002), nil).
		Once()
	_, otherErr := h.service.CreateAgentSession(otherCtx, rez.CreateAiAgentSessionParams{AgentName: "test-agent", Input: testAgentInput{}})
	s.NoError(otherErr, "another organization's budget is its own")
}

func (s *AiAgentSessionServiceSuite) TestNonReactiveAgentIsRefusedAtItsOwnCap() {
	ctx, h := s.newAgentSessionFixture()
	recordAgentTurnUsage(ctx, s.Require(), h.tdb, rezai.LearningExtractorAgentName, time.Now(), nonReactiveAgentTokenBudgets[rezai.LearningExtractorAgentName], 0, 0)

	_, refusedErr := h.service.CreateAgentSession(ctx, rez.CreateAiAgentSessionParams{AgentName: rezai.LearningExtractorAgentName, Input: testAgentInput{}})
	s.ErrorIs(refusedErr, errs.ErrAgentClassTokenBudgetUsed)
	s.NotErrorIs(refusedErr, errs.ErrAgentTokenBudgetUsed, "the organization's budget is not used")

	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(makeJobInsertResult(3031), nil).
		Times(2)
	for _, agentName := range []string{rezai.InvestigationAgent.Name, rezai.ChatAgent.Name} {
		_, createErr := h.service.CreateAgentSession(ctx, rez.CreateAiAgentSessionParams{AgentName: agentName, Input: testAgentInput{}})
		s.NoError(createErr, "%s has its own budget", agentName)
	}

	recordTurnUsage(ctx, s.Require(), h.tdb, time.Now(), agentTokenBudget, 0, 0)
	_, investigationErr := h.service.CreateAgentSession(ctx, rez.CreateAiAgentSessionParams{AgentName: rezai.InvestigationAgent.Name, Input: testAgentInput{}})
	s.ErrorIs(investigationErr, errs.ErrAgentTokenBudgetUsed, "the organization's budget bounds every agent")
}

func (s *AiAgentSessionServiceSuite) TestTurnRetriedInALaterMonthCountsItsRetry() {
	ctx, h := s.newAgentSessionFixture()
	now := time.Now().UTC()
	lastMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Add(-time.Hour)
	// failedLastMonth is a turn that failed last month after using the tokens.
	failedLastMonth := func(jobID int64, inputTokens int) *failedTurnFixture {
		f := s.newFailedTurnFixture(ctx, h, jobID)
		failTurn := h.tdb.Client(ctx).AgentTurn.UpdateOne(f.turn).
			SetStatus(at.StatusFailed).
			SetError("model unavailable").
			SetCreatedAt(lastMonth).
			SetStartedAt(lastMonth).
			SetFinishedAt(lastMonth).
			SetInputTokens(inputTokens)
		s.Require().NoError(failTurn.Exec(ctx))
		return f
	}
	f := failedLastMonth(3011, 1000)
	s.requireBudgetUsed(ctx, h, 0)

	h.jobs.EXPECT().
		Insert(mock.Anything, mock.Anything, mock.Anything).
		Return(makeJobInsertResult(3013), nil).
		Once()
	retried, retryErr := h.service.RetryAgentTurn(ctx, f.turn.ID)
	s.Require().NoError(retryErr)
	s.requireBudgetUsed(ctx, h, 1000, "a retry waiting in the queue counts what the turn used")
	f.runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Run(reportTurnUsage("test/model", 250, 0, 50, 0)).
		Return(&rez.AiAgentInvocationResult{Response: ai.NewModelTextMessage("done"), FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(f.worker.Work(ctx, makeAgentTurnJob(retried, 1)))

	// The turn's tokens are summed across attempts, so they count in the month its latest attempt started.
	s.requireBudgetUsed(ctx, h, 1300)

	s.Run("aborted queued retry does not keep counting without a start time", func() {
		abortedFixture := failedLastMonth(3015, 900)

		h.jobs.EXPECT().
			Insert(mock.Anything, mock.Anything, mock.Anything).
			Return(makeJobInsertResult(3016), nil).
			Once()
		retriedAborted, retryAbortedErr := h.service.RetryAgentTurn(ctx, abortedFixture.turn.ID)
		s.Require().NoError(retryAbortedErr)
		s.requireBudgetUsed(ctx, h, 2200)

		h.jobs.EXPECT().
			Cancel(mock.Anything, int64(3016)).
			Return(nil).
			Once()
		_, abortErr := h.service.AbortAgentTurn(ctx, retriedAborted.ID)
		s.Require().NoError(abortErr)
		s.requireBudgetUsed(ctx, h, 1300)
	})
}

func (s *AiAgentSessionServiceSuite) TestThirdRunningTurnOfAnOrganizationWaits() {
	ctx, h := s.newAgentSessionFixture()
	otherCtx, _ := s.SetupTestDatabase()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	startedAt := time.Now()
	for range maxRunningAgentTurns {
		running := s.createAgentSession(ctx, h.tdb, testAgentInput{})
		s.createAgentTurn(ctx, h.tdb, running, agentTurnSeed{status: at.StatusRunning, startedAt: &startedAt})
	}
	waiting := s.createAgentTurn(ctx, h.tdb, s.createAgentSession(ctx, h.tdb, testAgentInput{}), agentTurnSeed{riverJobID: 3021, status: at.StatusQueued})
	other := s.createAgentTurn(otherCtx, h.tdb, s.createAgentSession(otherCtx, h.tdb, testAgentInput{}), agentTurnSeed{riverJobID: 3022, status: at.StatusQueued})

	waitErr := worker.Work(ctx, makeAgentTurnJob(waiting, 1))
	s.ErrorIs(waitErr, &river.JobSnoozeError{})
	stillQueued, queuedErr := h.service.GetAgentTurn(ctx, waiting.ID)
	s.Require().NoError(queuedErr)
	s.Equal(at.StatusQueued, stillQueued.Status)

	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(&rez.AiAgentInvocationResult{Response: ai.NewModelTextMessage("done"), FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(otherCtx, makeAgentTurnJob(other, 1)), "another organization's turn is not held")
}

func (s *AiAgentSessionServiceSuite) TestRunningNonReactiveTurnLeavesTheOtherForReactiveAgents() {
	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, nil)
	s.Require().NoError(workerErr)
	namedSession := func(agentName string) *ent.AgentSession {
		session, createErr := h.tdb.Client(ctx).AgentSession.Create().SetAgentName(agentName).Save(ctx)
		s.Require().NoError(createErr)
		return session
	}
	startedAt := time.Now()
	s.createAgentTurn(ctx, h.tdb, namedSession(rezai.LearningExtractorAgentName), agentTurnSeed{status: at.StatusRunning, startedAt: &startedAt})
	extraction := s.createAgentTurn(ctx, h.tdb, namedSession(rezai.LearningExtractorAgentName), agentTurnSeed{riverJobID: 3041, status: at.StatusQueued})
	investigation := s.createAgentTurn(ctx, h.tdb, namedSession(rezai.InvestigationAgent.Name), agentTurnSeed{riverJobID: 3042, status: at.StatusQueued})

	waitErr := worker.Work(ctx, makeAgentTurnJob(extraction, 1))
	s.ErrorIs(waitErr, &river.JobSnoozeError{}, "a second non-reactive turn waits")
	stillQueued, queuedErr := h.service.GetAgentTurn(ctx, extraction.ID)
	s.Require().NoError(queuedErr)
	s.Equal(at.StatusQueued, stillQueued.Status)

	runtime.EXPECT().
		InvokeAgentTurn(mock.Anything, mock.Anything).
		Return(&rez.AiAgentInvocationResult{Response: ai.NewModelTextMessage("done"), FinishReason: aix.AgentFinishReasonStop}, nil).
		Once()
	h.msgs.EXPECT().
		Publish(mock.Anything, mock.IsType(&rezai.EventOnAgentTurnFinished{})).
		Return(nil).
		Once()
	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(investigation, 1)))
	finished, finishedErr := h.service.GetAgentTurn(ctx, investigation.ID)
	s.Require().NoError(finishedErr)
	s.Equal(at.StatusCompleted, finished.Status, "the investigation turn runs beside the non-reactive one")
}

func (s *AiAgentSessionServiceSuite) TestNonReactiveTurnQueuedUnderBudgetIsRefusedWhenClaimedOverIt() {
	ctx, h := s.newAgentSessionFixture()
	runtime := mocks.NewMockAiAgentCatalogue(s.T())
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, runtime, h.service)
	s.Require().NoError(workerErr)
	h.jobs.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), mock.Anything).
		Return(makeJobInsertResult(3051), nil).
		Once()
	params := rez.CreateAiAgentSessionParams{AgentName: rezai.LearningExtractorAgentName, Input: testAgentInput{}}
	session, createErr := h.service.CreateAgentSession(ctx, params)
	s.Require().NoError(createErr, "the session is created under its agent's cap")
	queued, queuedErr := h.service.GetLatestTurnForSession(ctx, session.ID)
	s.Require().NoError(queuedErr)
	// Another extraction used the rest of the cap before this turn's claim.
	recordAgentTurnUsage(ctx, s.Require(), h.tdb, rezai.LearningExtractorAgentName, time.Now(), nonReactiveAgentTokenBudgets[rezai.LearningExtractorAgentName], 0, 0)

	s.Require().NoError(worker.Work(ctx, makeAgentTurnJob(queued, 1)), "the agent is not invoked")
	refused, refusedErr := h.service.GetAgentTurn(ctx, queued.ID)
	s.Require().NoError(refusedErr)
	s.Equal(at.StatusFailed, refused.Status, "another attempt would be refused the same way")
	s.Equal(rezai.AgentTurnFinishReasonBudget, refused.FinishReason)
	s.Require().NotNil(refused.Error)
	s.Equal(errs.ErrAgentClassTokenBudgetUsed.Error(), *refused.Error)
	s.Zero(refused.InputTokens)
}

func (s *AiAgentSessionServiceSuite) TestRetriedAttemptKeepsEarlierAttemptsOfferedTools() {
	ctx, h := s.newAgentSessionFixture()
	worker, workerErr := NewInvokeAgentTurnWorker(rez.AiConfig{}, h.tdb, h.msgs, nil, h.service)
	s.Require().NoError(workerErr)
	turn := s.createAgentTurn(ctx, h.tdb, s.createAgentSession(ctx, h.tdb, testAgentInput{}), agentTurnSeed{status: at.StatusRunning})
	attempt := func(usage rezai.TurnUsage) {
		current, getErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
		s.Require().NoError(getErr)
		s.Require().NoError(worker.addAttemptUsage(h.tdb.Client(ctx), current, usage).Exec(ctx))
	}

	attempt(rezai.TurnUsage{ModelCalls: 1, OfferedTools: []string{"read_entity", "read_signal_metric"}})
	attempt(rezai.TurnUsage{})
	attempt(rezai.TurnUsage{ModelCalls: 1, OfferedTools: []string{"publish_investigation_answer", "read_entity"}})

	saved, getErr := h.tdb.Client(ctx).AgentTurn.Get(ctx, turn.ID)
	s.Require().NoError(getErr)
	s.Equal([]string{"publish_investigation_answer", "read_entity", "read_signal_metric"}, saved.OfferedTools,
		"the kept messages' calls stay among the turn's offered tools")
}
