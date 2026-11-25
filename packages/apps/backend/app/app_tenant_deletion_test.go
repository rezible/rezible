package app

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentturn"
	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/internal/postgres/migrations"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
)

type tenantDeletionTestEvent struct{}

func (tenantDeletionTestEvent) MessageName() string { return "test.tenant-deletion.v1" }

// tenantRows counts the tenant's rows in every table with a tenant column, the message outbox among them, and
// its jobs.
func (ah *appHarness) tenantRows(ctx context.Context, tenantID int) map[string]int {
	ah.suite.T().Helper()
	require := ah.suite.Require()
	rows, queryErr := ah.pool.Query(ctx, `SELECT table_name FROM information_schema.columns
		WHERE column_name = 'tenant_id' AND table_schema = current_schema()`)
	require.NoError(queryErr)
	var tables []string
	for rows.Next() {
		var table string
		require.NoError(rows.Scan(&table))
		tables = append(tables, table)
	}
	require.NoError(rows.Err())
	require.NotEmpty(tables)

	counts := make(map[string]int)
	countRows := func(name, query string, arg any) {
		var count int
		require.NoError(ah.pool.QueryRow(ctx, query, arg).Scan(&count), name)
		counts[name] = count
	}
	for _, table := range tables {
		countRows(table, `SELECT count(*) FROM "`+table+`" WHERE tenant_id = $1`, tenantID)
	}
	countRows("jobs", "SELECT count(*) FROM river.river_job WHERE metadata @> $1::jsonb", execution.TenantMetadataFilter(tenantID))
	return counts
}

func (s *BackendSuite) TestTenantDeletionDeletesOnlyItsData() {
	ah := s.newAppHarness(appTestOptions{DebugMode: true, ModelAction: incidentalInvestigationModel})
	ctx := s.T().Context()
	keptCtx, kept := ah.NewIdentity("Kept")
	goneCtx, gone := ah.NewIdentity("Gone")
	s.Require().NoError(seedDemoData(keptCtx, ah.app), "seed the kept tenant")
	s.Require().NoError(seedDemoData(goneCtx, ah.app), "seed the deleted tenant")
	ah.Settle(ctx)

	// A job waiting to run and a message in the outbox. The message is acked, so the forwarder leaves it in
	// place for the deletion to find.
	jobOpts := &river.InsertOpts{ScheduledAt: time.Now().Add(24 * time.Hour)}
	_, insertErr := ah.app.mustInvoke[rez.JobService]().Insert(goneCtx, jobs.ReconcileInvestigation{InvestigationID: uuid.New()}, jobOpts)
	s.Require().NoError(insertErr)
	publishErr := ah.database.WithTx(goneCtx, func(ctx context.Context, _ *ent.Client) error {
		if publishErr := ah.app.mustInvoke[rez.MessageQueue]().Publish(ctx, tenantDeletionTestEvent{}); publishErr != nil {
			return publishErr
		}
		outboxTx, txErr := ent.ExtractPgxTx(ent.TxFromContext(ctx))
		if txErr != nil {
			return txErr
		}
		ackMessages := "UPDATE " + migrations.OutboxTableName + " SET acked = true WHERE " + migrations.OutboxTenantColumn + " = $1"
		_, ackErr := outboxTx.Exec(ctx, ackMessages, gone.Session.TenantID)
		return ackErr
	})
	s.Require().NoError(publishErr)

	// A question and an evidence revision each hold an agent turn by a key that refuses deleting the turn on
	// its own, so the deletion has to pass through them.
	goneClient := ah.Client(goneCtx)
	session, sessionErr := goneClient.AgentSession.Query().First(goneCtx)
	s.Require().NoError(sessionErr)
	investigation, investigationErr := goneClient.Investigation.Query().First(goneCtx)
	s.Require().NoError(investigationErr)
	newTurn := func(sequence int) uuid.UUID {
		createTurn := goneClient.AgentTurn.Create().
			SetAgentSessionID(session.ID).
			SetSequence(sequence).
			SetRiverJobID(0).
			SetStatus(agentturn.StatusCompleted)
		turn, turnErr := createTurn.Save(goneCtx)
		s.Require().NoError(turnErr)
		return turn.ID
	}
	createQuestion := goneClient.InvestigationUserInput.Create().
		SetInvestigationID(investigation.ID).
		SetUserID(gone.Session.UserID).
		SetText("Why did checkout slow down?").
		SetKey("question").
		SetAgentTurnID(newTurn(1000))
	s.Require().NoError(createQuestion.Exec(goneCtx))
	createRevision := goneClient.InvestigationEvidenceRevision.Create().
		SetInvestigationID(investigation.ID).
		SetExplanation("New evidence.").
		SetKey("revision").
		SetAgentTurnID(newTurn(1001))
	s.Require().NoError(createRevision.Exec(goneCtx))

	// A default holds an environment by a key that refuses deleting the environment on its own.
	integration, integrationErr := goneClient.Integration.Query().First(goneCtx)
	s.Require().NoError(integrationErr)
	createEnvironment := goneClient.Environment.Create().
		SetDisplayName("Staging").
		SetIsProduction(false).
		SetWatchMode(environment.WatchModePassive)
	staging, environmentErr := createEnvironment.Save(goneCtx)
	s.Require().NoError(environmentErr)
	createAlias := goneClient.EnvironmentAlias.Create().
		SetEnvironmentID(staging.ID).
		SetValue("stg")
	s.Require().NoError(createAlias.Exec(goneCtx))
	setDefault := goneClient.Integration.UpdateOneID(integration.ID).SetDefaultEnvironmentID(staging.ID)
	s.Require().NoError(setDefault.Exec(goneCtx))

	keptBefore := ah.tenantRows(ctx, kept.Session.TenantID)
	goneBefore := ah.tenantRows(ctx, gone.Session.TenantID)
	for _, name := range []string{"incidents", "situations", "investigations", "investigation_user_inputs",
		"investigation_evidence_revisions", "agent_turns", "alert_instances", "knowledge_entities",
		"normalized_events", "documents", "integrations", "environments", "environment_alias", "users", "jobs", migrations.OutboxTableName} {
		s.Positive(goneBefore[name], "the deleted tenant has %s", name)
	}

	goneOrg, orgErr := ah.Client(goneCtx).Organization.Query().Only(goneCtx)
	s.Require().NoError(orgErr)
	keptOrg, orgErr := ah.Client(keptCtx).Organization.Query().Only(keptCtx)
	s.Require().NoError(orgErr)

	_, forbiddenErr := ah.app.mustInvoke[rez.TenantService]().DescribeTenant(goneCtx, gone.Session.TenantID)
	s.ErrorIs(forbiddenErr, errs.ErrForbidden, "only the system can describe a tenant")
	_, forbiddenErr = ah.app.mustInvoke[rez.TenantService]().DeleteTenant(goneCtx, gone.Session.TenantID)
	s.ErrorIs(forbiddenErr, errs.ErrForbidden, "only the system can delete a tenant")
	for _, confirm := range []string{"", keptOrg.AuthProviderID} {
		outcome, confirmErr := deleteTenant(ctx, ah.app, gone.Session.TenantID, confirm)
		s.ErrorIs(confirmErr, ErrTenantDeletionUnconfirmed, "confirm %q", confirm)
		s.Require().NotNil(outcome)
		s.Require().NotNil(outcome.Summary)
		s.Equal(goneOrg.AuthProviderID, outcome.Summary.AuthProviderID, "the refusal names the accounts id to confirm with")
		s.Nil(outcome.Deletion)
	}
	s.Equal(goneBefore, ah.tenantRows(ctx, gone.Session.TenantID), "nothing is deleted without confirmation")

	outcome, deleteErr := deleteTenant(ctx, ah.app, gone.Session.TenantID, goneOrg.AuthProviderID)
	s.Require().NoError(deleteErr)
	s.Require().NotNil(outcome.Deletion)

	for name, count := range ah.tenantRows(ctx, gone.Session.TenantID) {
		s.Zero(count, "%s names the deleted tenant", name)
	}
	s.Equal(keptBefore, ah.tenantRows(ctx, kept.Session.TenantID), "the other tenant's data is unchanged")
}
