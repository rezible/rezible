package db

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"

	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	kev "github.com/rezible/rezible/ent/knowledgeevidence"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/schema/schematypes"
	sae "github.com/rezible/rezible/ent/systemanalysisentity"
	saes "github.com/rezible/rezible/ent/systemanalysisentrysubject"
	sar "github.com/rezible/rezible/ent/systemanalysisrelationship"
)

type InvestigationServiceSuite struct {
	dbTestSuite
}

func TestInvestigationServiceSuite(t *testing.T) {
	suite.Run(t, &InvestigationServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// investigationServiceFixture holds the database the InvestigationServiceSuite tests use.
type investigationServiceFixture struct {
	s   *InvestigationServiceSuite
	tdb rez.Database
}

func (s *InvestigationServiceSuite) newInvestigationServiceFixture(ctx context.Context, tdb rez.Database) *investigationServiceFixture {
	return &investigationServiceFixture{s: s, tdb: tdb}
}

func (f *investigationServiceFixture) newService(jobService *mocks.MockJobService) *InvestigationService {
	analyses, analysesErr := NewSystemAnalysisService(f.tdb)
	f.s.Require().NoError(analysesErr)
	messageQueue := mocks.NewMockMessageQueue(f.s.T())
	messageQueue.EXPECT().
		Publish(mock.Anything, mock.Anything).
		Return(nil).
		Maybe()
	agentService, agentServiceErr := NewAiAgentSessionService(f.tdb, jobService, messageQueue)
	f.s.Require().NoError(agentServiceErr)
	return NewInvestigationService(f.tdb, agentService, jobService, messageQueue, analyses)
}

func (s *InvestigationServiceSuite) expectFirstTurnJob(jobService *mocks.MockJobService, result *rivertype.JobInsertResult, insertErr error) {
	jobService.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Return(result, insertErr).
		Once()
}

func (f *investigationServiceFixture) createAnalysis(ctx context.Context) *ent.SystemAnalysis {
	analysis, analysisErr := f.tdb.Client(ctx).SystemAnalysis.Create().Save(ctx)
	f.s.Require().NoError(analysisErr)

	return analysis
}

func (s *InvestigationServiceSuite) TestCreateInvestigationUsesPreparedAnalysisAndPreservesContext() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newInvestigationServiceFixture(ctx, tdb)
	client := tdb.Client(ctx)
	now := time.Now().UTC()

	createSource := client.KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service")
	source, sourceErr := createSource.Save(ctx)
	s.Require().NoError(sourceErr)

	createTarget := client.KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("database")
	target, targetErr := createTarget.Save(ctx)
	s.Require().NoError(targetErr)

	createRelationship := client.KnowledgeRelationship.Create().
		SetPredicate(knr.PredicateDependsOn).
		SetSourceEntityID(source.ID).
		SetTargetEntityID(target.ID)
	relationship, relationshipErr := createRelationship.Save(ctx)
	s.Require().NoError(relationshipErr)

	encodedAttributes, encodeErr := projections.EncodeAttributes(struct{}{})
	s.Require().NoError(encodeErr)

	providerResourceRef := "service:" + uuid.NewString()
	createEvent := client.NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("investigation-tests").
		SetProviderResourceRef(providerResourceRef).
		SetProviderEventSource("investigation-tests").
		SetProviderEventRef(uuid.NewString()).
		SetKind("deployment").
		SetAttributes(encodedAttributes).
		SetOccurredAt(now).
		SetLastOccurredAt(now).
		SetReceivedAt(now)
	event, eventErr := createEvent.Save(ctx)
	s.Require().NoError(eventErr)

	createAlias := client.KnowledgeSubjectAlias.Create().
		SetAuthority(schematypes.KnowledgeAuthorityDeclared).
		SetSubjectKind(ksa.SubjectKindEntity).
		SetProvider("test").
		SetProviderNamespace("investigation-tests").
		SetProviderResourceRef(providerResourceRef).
		SetEntityID(source.ID)
	alias, aliasErr := createAlias.Save(ctx)
	s.Require().NoError(aliasErr)

	createEvidence := client.KnowledgeEvidence.Create().
		SetEventID(event.ID).
		SetSubjectAliasID(alias.ID).
		SetKind(kev.KindObserved).
		SetAssertion("deployment_observed").
		SetEffectiveAt(now).
		SetSubjectState(schematypes.KnowledgeGraphSubjectState{
			DisplayName: "Checkout API",
		})
	evidence, evidenceErr := createEvidence.Save(ctx)
	s.Require().NoError(evidenceErr)

	analysisService, analysisServiceErr := NewSystemAnalysisService(tdb)
	s.Require().NoError(analysisServiceErr)

	analysis := f.createAnalysis(ctx)
	includeSystemAnalysisSubjectsParams := rez.IncludeSystemAnalysisSubjectsParams{
		AnalysisId:      analysis.ID,
		RelationshipIds: []uuid.UUID{relationship.ID},
	}

	s.Require().NoError(analysisService.IncludeSystemAnalysisSubjects(ctx, includeSystemAnalysisSubjectsParams))

	entryParams := rez.SetSystemAnalysisEntryParams{
		AnalysisID: analysis.ID,
		Kind:       "observation",
		Title:      "Payment error rate increased",
		Body:       "A deployment preceded the increase.",
		SetSubjects: []rez.SetSystemAnalysisEntrySubjectParams{
			{
				Role:              "primary",
				KnowledgeEntityID: &source.ID,
			},
			{
				Role:                    "affected",
				KnowledgeRelationshipID: &relationship.ID,
			},
			{
				Role:                "evidence_for",
				KnowledgeEvidenceID: &evidence.ID,
			},
		},
	}
	entry, entryErr := analysisService.SetSystemAnalysisEntry(ctx, uuid.Nil, entryParams)
	s.Require().NoError(entryErr)

	jobService := mocks.NewMockJobService(s.T())
	s.expectFirstTurnJob(jobService, &rivertype.JobInsertResult{
		Job: &rivertype.JobRow{
			ID: 1001,
		},
	}, nil)
	service := f.newService(jobService)
	investigationParams := rez.CreateInvestigationParams{
		AnalysisID: analysis.ID,
		Query:      "  Why did the payment error rate increase?  ",
	}

	investigation, createErr := service.CreateInvestigation(ctx, investigationParams)
	s.Require().NoError(createErr)
	s.NotEqual(uuid.Nil, investigation.ID)
	s.Equal(analysis.ID, investigation.SystemAnalysisID)
	s.Require().NotNil(investigation.Edges.SystemAnalysis)
	s.Require().NotNil(investigation.Edges.AgentSession)

	var sessionInput rezai.InvestigationAgentSessionInput
	s.Require().NoError(json.Unmarshal(investigation.Edges.AgentSession.Input, &sessionInput))
	s.Equal("Why did the payment error rate increase?", sessionInput.Query)
	querySystemAnalysisEntity := client.SystemAnalysisEntity.Query().
		Where(sae.AnalysisID(analysis.ID))
	systemAnalysisEntityCount, systemAnalysisEntityCountErr := querySystemAnalysisEntity.Count(ctx)
	s.Require().NoError(systemAnalysisEntityCountErr)

	s.Equal(2, systemAnalysisEntityCount)
	querySystemAnalysisRelationship := client.SystemAnalysisRelationship.Query().
		Where(sar.AnalysisID(analysis.ID))
	systemAnalysisRelationshipCount, systemAnalysisRelationshipCountErr := querySystemAnalysisRelationship.Count(ctx)
	s.Require().NoError(systemAnalysisRelationshipCountErr)

	s.Equal(1, systemAnalysisRelationshipCount)

	queryEntrySubjects := client.SystemAnalysisEntrySubject.Query().
		Where(saes.EntryID(entry.ID))
	entrySubjects, entrySubjectsErr := queryEntrySubjects.All(ctx)
	s.Require().NoError(entrySubjectsErr)
	s.Require().Len(entrySubjects, 3)
	var attachedEvidence bool
	for _, subject := range entrySubjects {
		attachedEvidence = attachedEvidence || (subject.KnowledgeEvidenceID != nil && *subject.KnowledgeEvidenceID == evidence.ID)
	}
	s.True(attachedEvidence)
}

func (s *InvestigationServiceSuite) TestCreateInvestigationValidatesOwnershipQuestionAndEmptyAnalysis() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newInvestigationServiceFixture(ctx, tdb)
	analysis := f.createAnalysis(ctx)
	jobService := mocks.NewMockJobService(s.T())
	s.expectFirstTurnJob(jobService, &rivertype.JobInsertResult{
		Job: &rivertype.JobRow{
			ID: 1001,
		},
	}, nil)
	service := f.newService(jobService)

	missingAnalysisParams := rez.CreateInvestigationParams{
		Query: "question",
	}

	_, missingAnalysisErr := service.CreateInvestigation(ctx, missingAnalysisParams)
	s.ErrorIs(missingAnalysisErr, errs.ErrInvalidInput)
	missingQuestionParams := rez.CreateInvestigationParams{
		AnalysisID: analysis.ID,
		Query:      " \t ",
	}

	_, missingQuestionErr := service.CreateInvestigation(ctx, missingQuestionParams)
	s.ErrorIs(missingQuestionErr, errs.ErrInvalidInput)

	investigationParams := rez.CreateInvestigationParams{
		AnalysisID: analysis.ID,
		Query:      "Question about empty context",
	}

	investigation, createErr := service.CreateInvestigation(ctx, investigationParams)
	s.Require().NoError(createErr)
	s.NotEqual(uuid.Nil, investigation.ID)
	querySystemAnalysisEntity := tdb.Client(ctx).SystemAnalysisEntity.Query().
		Where(sae.AnalysisID(analysis.ID))
	systemAnalysisEntityCount, systemAnalysisEntityCountErr := querySystemAnalysisEntity.Count(ctx)
	s.Require().NoError(systemAnalysisEntityCountErr)

	s.Equal(0, systemAnalysisEntityCount)
	querySystemAnalysisRelationship := tdb.Client(ctx).SystemAnalysisRelationship.Query().
		Where(sar.AnalysisID(analysis.ID))
	systemAnalysisRelationshipCount, systemAnalysisRelationshipCountErr := querySystemAnalysisRelationship.Count(ctx)
	s.Require().NoError(systemAnalysisRelationshipCountErr)

	s.Equal(0, systemAnalysisRelationshipCount)
	tenantInputParams := rez.SubmitInvestigationUserInputParams{
		InvestigationID: investigation.ID,
		Text:            "follow-up question",
		SubmissionKey:   "tenant-context-is-not-a-user",
	}

	_, tenantInputErr := service.SubmitInvestigationUserInput(ctx, tenantInputParams)
	s.ErrorIs(tenantInputErr, errs.ErrInvalidInput)

	inUseParams := rez.CreateInvestigationParams{
		AnalysisID: analysis.ID,
		Query:      "second question",
	}

	_, inUseErr := service.CreateInvestigation(ctx, inUseParams)
	s.ErrorIs(inUseErr, errs.ErrConflict)
	investigationCount, investigationCountErr := tdb.Client(ctx).Investigation.Query().Count(ctx)
	s.Require().NoError(investigationCountErr)

	s.Equal(1, investigationCount)
}

func (s *InvestigationServiceSuite) TestCreateInvestigationRollsBackWhenSessionStartupCannotBeQueued() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newInvestigationServiceFixture(ctx, tdb)
	analysis := f.createAnalysis(ctx)
	jobService := mocks.NewMockJobService(s.T())
	s.expectFirstTurnJob(jobService, nil, errors.New("queue unavailable"))
	service := f.newService(jobService)

	createParams := rez.CreateInvestigationParams{
		AnalysisID: analysis.ID,
		Query:      "Question requiring a queued agent",
	}

	_, createErr := service.CreateInvestigation(ctx, createParams)
	s.Error(createErr)
	investigationCount, investigationCountErr := tdb.Client(ctx).Investigation.Query().Count(ctx)
	s.Require().NoError(investigationCountErr)

	s.Equal(0, investigationCount)
	agentSessionCount, agentSessionCountErr := tdb.Client(ctx).AgentSession.Query().Count(ctx)
	s.Require().NoError(agentSessionCountErr)

	s.Equal(0, agentSessionCount)
}

func (s *InvestigationServiceSuite) TestConcurrentInvestigationsClaimAnalysisOnlyOnce() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newInvestigationServiceFixture(ctx, tdb)
	analysis := f.createAnalysis(ctx)
	jobService := mocks.NewMockJobService(s.T())
	enteredSessionStart := make(chan struct{}, 2)
	releaseSessionStart := make(chan struct{})
	createResults := make(chan error, 2)
	jobService.EXPECT().
		Insert(mock.Anything, mock.IsType(jobs.InvokeAgentTurn{}), (*river.InsertOpts)(nil)).
		Run(func(context.Context, river.JobArgs, *river.InsertOpts) {
			enteredSessionStart <- struct{}{}
			<-releaseSessionStart
		}).
		Return(&rivertype.JobInsertResult{
			Job: &rivertype.JobRow{
				ID: 1001,
			},
		}, nil).
		Twice()
	service := f.newService(jobService)
	for range 2 {
		go func() {
			createParams := rez.CreateInvestigationParams{
				AnalysisID: analysis.ID,
				Query:      "Concurrent analysis question",
			}

			_, createErr := service.CreateInvestigation(ctx, createParams)
			createResults <- createErr
		}()
	}

	for range 2 {
		select {
		case <-enteredSessionStart:
		case <-time.After(5 * time.Second):
			close(releaseSessionStart)
			s.FailNow("both requests did not reach session startup")
		}
	}
	close(releaseSessionStart)

	var conflictCount int
	for range 2 {
		createErr := <-createResults
		if createErr != nil {
			s.ErrorIs(createErr, errs.ErrConflict)
			conflictCount++
		}
	}
	s.Equal(1, conflictCount)
	investigationCount, investigationCountErr := tdb.Client(ctx).Investigation.Query().Count(ctx)
	s.Require().NoError(investigationCountErr)

	s.Equal(1, investigationCount)
	agentSessionCount, agentSessionCountErr := tdb.Client(ctx).AgentSession.Query().Count(ctx)
	s.Require().NoError(agentSessionCountErr)

	s.Equal(1, agentSessionCount)
}
