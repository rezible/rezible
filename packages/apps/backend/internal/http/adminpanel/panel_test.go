package adminpanel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/ent/situationjudgment"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
)

type PanelSuite struct {
	test.Suite
}

func TestPanelSuite(t *testing.T) {
	suite.Run(t, &PanelSuite{Suite: test.NewSuite()})
}

var testPanelConfig = rez.AdminPanelConfig{Username: "staff", Password: "secret"}

// createSituation creates an open candidate, raised and closed when the times are set.
func (s *PanelSuite) createSituation(ctx context.Context, db rez.Database, number int, raisedAt, closedAt *time.Time) *ent.Situation {
	create := db.Client(ctx).Situation.Create().
		SetNumber(number).
		SetEnvironmentID(s.ProductionEnvironmentID(ctx, db)).
		SetTitle("Situation " + strconv.Itoa(number)).
		SetOpenedAt(time.Now().Add(-time.Hour)).
		SetNillableRaisedAt(raisedAt).
		SetNillableClosedAt(closedAt)
	created, createErr := create.Save(ctx)
	s.Require().NoError(createErr)
	return created
}

func (s *PanelSuite) judge(ctx context.Context, db rez.Database, situationID uuid.UUID, decision situationjudgment.Decision, explanation string) {
	create := db.Client(ctx).SituationJudgment.Create().
		SetSituationID(situationID).
		SetJudgedAt(time.Now()).
		SetOutcome(situationjudgment.OutcomeNeedsDecision).
		SetDecision(decision).
		SetReasons([]schematypes.SituationReasonResult{}).
		SetCitedReasons([]schematypes.SituationRaiseReason{}).
		SetFacts(schematypes.SituationFacts{}).
		SetExplanation(explanation).
		SetJudge("rules").
		SetFingerprint(explanation)
	s.Require().NoError(create.Exec(ctx))
}

// receiveEvent stores a notification of kind received at receivedAt about something that occurred a day earlier.
func (s *PanelSuite) receiveEvent(ctx context.Context, db rez.Database, kind string, receivedAt time.Time) {
	create := db.Client(ctx).NormalizedEvent.Create().
		SetProvider("test").
		SetProviderNamespace("").
		SetProviderResourceRef(uuid.NewString()).
		SetKind(kind).
		SetProviderEventSource("webhook").
		SetProviderEventRef(uuid.NewString()).
		SetAttributes([]byte("{}")).
		SetOccurredAt(receivedAt.Add(-24 * time.Hour)).
		SetLastOccurredAt(receivedAt.Add(-24 * time.Hour)).
		SetReceivedAt(receivedAt)
	s.Require().NoError(create.Exec(ctx))
}

// insertJob stores a job in the given state, with the encoded execution context of tenantID under
// execution.MetadataKey, or none for a system job. A real job service cannot leave a job failed without running
// it, so the row is written directly.
func (s *PanelSuite) insertJob(db rez.Database, tenantID *int, state string) int64 {
	ctx := execution.NewSystemContext(s.T().Context())
	metadata := map[string]any{}
	if tenantID != nil {
		encoded, encodeErr := execution.GetContext(execution.NewTenantContext(ctx, *tenantID)).Encode()
		s.Require().NoError(encodeErr)
		metadata[execution.MetadataKey] = json.RawMessage(encoded)
	}
	metadataJSON, marshalErr := json.Marshal(metadata)
	s.Require().NoError(marshalErr)

	var id int64
	insertErr := db.WithTx(ctx, func(ctx context.Context, _ *ent.Client) error {
		jobsTx, txErr := ent.ExtractPgxTx(ent.TxFromContext(ctx))
		if txErr != nil {
			return txErr
		}
		insertJob := `INSERT INTO river.river_job (args, kind, max_attempts, metadata, state, attempt, finalized_at, errors)
			VALUES ('{}', 'test-job', 3, $1, $2::river.river_job_state, 3,
				CASE WHEN $2 IN ('completed', 'discarded') THEN now() END,
				ARRAY[jsonb_build_object('attempt', 3, 'at', now(), 'error', 'job ' || $2 || ' failed', 'trace', '')])
			RETURNING id`
		return jobsTx.QueryRow(ctx, insertJob, metadataJSON, state).Scan(&id)
	})
	s.Require().NoError(insertErr)
	return id
}

func failedJobIDs(jobs []failedJob) []int64 {
	ids := make([]int64, 0, len(jobs))
	for _, job := range jobs {
		ids = append(ids, job.ID)
	}
	return ids
}

func (s *PanelSuite) TestOrganizationsShowTheirOwnState() {
	_, db := s.SetupTestDatabase(test.WithFreshDatabase())
	_, alice := s.NewIdentity(db, "Alice")
	_, bob := s.NewIdentity(db, "Bob")
	aliceTenant, bobTenant := alice.Session.TenantID, bob.Session.TenantID
	aliceCtx := execution.NewTenantContext(s.T().Context(), aliceTenant)
	bobCtx := execution.NewTenantContext(s.T().Context(), bobTenant)
	now := time.Now()

	s.createSituation(aliceCtx, db, 1, nil, nil)
	s.createSituation(aliceCtx, db, 2, &now, nil)
	held := s.createSituation(aliceCtx, db, 3, nil, nil)
	s.judge(aliceCtx, db, held.ID, situationjudgment.DecisionRaise, "Raise first.")
	s.judge(aliceCtx, db, held.ID, situationjudgment.DecisionHold, "No reason to raise was met.")
	s.createSituation(aliceCtx, db, 4, &now, &now)
	muted := s.createSituation(aliceCtx, db, 5, nil, nil)
	s.Require().NoError(db.Client(aliceCtx).Situation.UpdateOne(muted).SetMutedAt(now).Exec(aliceCtx))
	s.createSituation(bobCtx, db, 1, &now, nil)

	monthStart := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	s.receiveEvent(aliceCtx, db, projections.KindAlertInstance, monthStart.Add(-time.Hour))
	s.receiveEvent(aliceCtx, db, projections.KindAlertInstance, monthStart)
	s.receiveEvent(aliceCtx, db, "deployment", now)
	s.receiveEvent(bobCtx, db, projections.KindAlertInstance, now)

	aliceFailed := s.insertJob(db, &aliceTenant, "discarded")
	s.insertJob(db, &aliceTenant, "completed")
	bobFailed := s.insertJob(db, &bobTenant, "retryable")
	systemFailed := s.insertJob(db, nil, "discarded")

	panel, panelErr := NewPanel(testPanelConfig, db)
	s.Require().NoError(panelErr)
	systemCtx := execution.NewSystemContext(s.T().Context())

	alicePage, alicePageErr := panel.organizationPage(systemCtx, aliceTenant, now)
	s.Require().NoError(alicePageErr)
	s.Equal("Alice", alicePage.Name)
	s.Equal(1, alicePage.AlertsReceivedThisMonth, "counted by receipt, not by when the alert fired")
	s.Require().NotNil(alicePage.LastAlertReceivedAt)
	s.WithinDuration(monthStart, *alicePage.LastAlertReceivedAt, time.Millisecond)
	s.Equal(1, alicePage.WaitingSituations)
	s.Equal(1, alicePage.MutedSituations, "a muted candidate is not judged, so it is not waiting")
	s.Equal(1, alicePage.RaisedSituations, "the closed situation is not open")
	s.Equal([]heldSituation{{Reference: held.Reference(), Title: held.Title, Reason: "No reason to raise was met."}},
		alicePage.HeldSituations, "held by its latest judgment")
	s.Equal([]int64{aliceFailed}, failedJobIDs(alicePage.FailedJobs))
	s.Equal("job discarded failed", alicePage.FailedJobs[0].LastError)

	bobPage, bobPageErr := panel.organizationPage(systemCtx, bobTenant, now)
	s.Require().NoError(bobPageErr)
	s.Equal("Bob", bobPage.Name)
	s.Equal(1, bobPage.AlertsReceivedThisMonth)
	s.Zero(bobPage.WaitingSituations)
	s.Equal(1, bobPage.RaisedSituations)
	s.Empty(bobPage.HeldSituations)
	s.Equal([]int64{bobFailed}, failedJobIDs(bobPage.FailedJobs))

	index, indexErr := panel.indexPage(systemCtx)
	s.Require().NoError(indexErr)
	failedByTenant := make(map[int]int)
	for _, org := range index.Organizations {
		failedByTenant[org.TenantID] = org.FailedJobs
	}
	s.Equal(1, failedByTenant[aliceTenant])
	s.Equal(1, failedByTenant[bobTenant])
	s.Equal([]int64{systemFailed}, failedJobIDs(index.SystemFailedJobs), "system jobs are listed apart from organizations")

	_, missingErr := panel.organizationPage(systemCtx, bobTenant+1000, now)
	s.True(ent.IsNotFound(missingErr))
}

func (s *PanelSuite) TestEveryRouteRequiresCredentials() {
	_, db := s.SetupTestDatabase()
	_, alice := s.NewIdentity(db, "Alice")
	panel, panelErr := NewPanel(testPanelConfig, db)
	s.Require().NoError(panelErr)
	handler := panel.Handler()
	serve := func(path, username, password string) *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(s.T().Context(), http.MethodGet, path, nil)
		if username != "" {
			request.SetBasicAuth(username, password)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	organizationPath := "/organizations/" + strconv.Itoa(alice.Session.TenantID)
	for _, path := range []string{"/", organizationPath, "/missing"} {
		s.Equal(http.StatusUnauthorized, serve(path, "", "").Code, path)
		s.Equal(http.StatusUnauthorized, serve(path, "staff", "wrong").Code, path)
		s.Equal(http.StatusUnauthorized, serve(path, "other", "secret").Code, path)
	}

	index := serve("/", "staff", "secret")
	s.Equal(http.StatusOK, index.Code)
	s.Contains(index.Body.String(), organizationPath)
	organization := serve(organizationPath, "staff", "secret")
	s.Equal(http.StatusOK, organization.Code)
	s.Contains(organization.Body.String(), "Alice")
}

func (s *PanelSuite) TestMissingCredentialsPreventStartup() {
	_, db := s.SetupTestDatabase()
	for _, cfg := range []rez.AdminPanelConfig{
		{},
		{Username: "staff"},
		{Password: "secret"},
	} {
		_, panelErr := NewPanel(cfg, db)
		s.Error(panelErr)
		s.Error(Run(s.T().Context(), cfg, db), "the panel does not start")
	}
}
