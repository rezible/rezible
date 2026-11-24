package adminpanel

import (
	"context"
	"fmt"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/agentturn"
	"github.com/rezible/rezible/ent/integration"
	"github.com/rezible/rezible/ent/investigation"
	"github.com/rezible/rezible/ent/normalizedevent"
	"github.com/rezible/rezible/ent/organization"
	"github.com/rezible/rezible/ent/situation"
	"github.com/rezible/rezible/ent/situationjudgment"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/projections"
)

type (
	indexPage struct {
		Organizations []organizationSummary
		// SystemFailedJobs are failed jobs that run as the system and name no organization.
		SystemFailedJobs []failedJob
	}

	organizationSummary struct {
		TenantID   int
		Name       string
		AccountsID string
		FailedJobs int
	}

	organizationPage struct {
		TenantID   int
		Name       string
		AccountsID string
		MonthStart time.Time

		Integrations []integrationRow

		AlertsReceivedThisMonth int
		LastAlertReceivedAt     *time.Time

		WaitingSituations int
		RaisedSituations  int
		MutedSituations   int
		HeldSituations    []heldSituation

		InvestigationsThisMonth int
		TurnsThisMonth          int
		InputTokens             int
		CachedInputTokens       int
		OutputTokens            int

		FailedJobs []failedJob
	}

	integrationRow struct {
		Provider            string
		DisplayName         string
		InstalledAt         time.Time
		LastEventReceivedAt *time.Time
		LastSyncedAt        *time.Time
	}

	// heldSituation is an open candidate whose latest judgment held it rather than raising it.
	heldSituation struct {
		Reference string
		Title     string
		Reason    string
	}

	failedJob struct {
		ID        int64
		Kind      string
		State     string
		Attempt   int
		At        time.Time
		LastError string
	}
)

// failedJobsLimit is how many of the newest failed jobs a page lists.
const failedJobsLimit = 50

// Failed jobs have failed their last attempt (discarded) or wait to retry after a failed one (retryable). A job
// names its tenant in its execution context metadata; a system job has none.
const (
	jobExecutionContext = "metadata->'" + execution.MetadataKey + "'"
	// jobTenantID is the tenant a job's encoded execution context names, or NULL for a system job.
	jobTenantID       = "(" + jobExecutionContext + "->'ctx'->'auth'->>'tenant_id')::int"
	failedJobsColumns = `SELECT id, kind, state, attempt, coalesce(finalized_at, attempted_at, scheduled_at),
		coalesce(errors[cardinality(errors)]->>'error', '')
		FROM river.river_job
		WHERE state IN ('discarded', 'retryable')`
	failedSystemJobs = failedJobsColumns + `
		AND ` + jobExecutionContext + ` IS NULL
		ORDER BY id DESC LIMIT $1`
)

var (
	failedJobsTenantFailures = `SELECT ` + jobTenantID + `, count(*)
		FROM river.river_job
		WHERE state IN ('discarded', 'retryable') AND ` + jobExecutionContext + ` IS NOT NULL
		GROUP BY 1`
	failedJobsOfTenant = failedJobsColumns + `
		AND ` + jobTenantID + ` = $1
		ORDER BY id DESC LIMIT $2`
)

// indexPage lists every organization with its failed job count, and the failed system jobs. ctx is the system's.
func (p *Panel) indexPage(ctx context.Context) (*indexPage, error) {
	return ent.WithTxReturning(ctx, p.db, func(ctx context.Context, tx *ent.Client) (*indexPage, error) {
		queryOrganizations := tx.Organization.Query().
			Order(organization.ByName(), organization.ByTenantID())
		organizations, queryErr := queryOrganizations.All(ctx)
		if queryErr != nil {
			return nil, fmt.Errorf("list organizations: %w", queryErr)
		}
		jobsTx, jobsTxErr := ent.ExtractPgxTx(ent.TxFromContext(ctx))
		if jobsTxErr != nil {
			return nil, fmt.Errorf("job queue transaction: %w", jobsTxErr)
		}
		failuresByTenant, failuresErr := p.countTenantFailedJobs(ctx, jobsTx)
		if failuresErr != nil {
			return nil, failuresErr
		}
		systemJobs, systemJobsErr := p.listFailedJobs(ctx, jobsTx, failedSystemJobs, failedJobsLimit)
		if systemJobsErr != nil {
			return nil, fmt.Errorf("list failed system jobs: %w", systemJobsErr)
		}

		page := &indexPage{SystemFailedJobs: systemJobs}
		for _, org := range organizations {
			page.Organizations = append(page.Organizations, organizationSummary{
				TenantID:   org.TenantID,
				Name:       org.Name,
				AccountsID: org.AuthProviderID,
				FailedJobs: failuresByTenant[org.TenantID],
			})
		}
		return page, nil
	})
}

// organizationPage reads the organization's current state, with this month's activity counted from the start
// of now's month in UTC. ctx is the system's; the organization's data is read in its own tenant.
func (p *Panel) organizationPage(ctx context.Context, tenantID int, now time.Time) (*organizationPage, error) {
	ctx = execution.NewTenantContext(ctx, tenantID)
	now = now.UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return ent.WithTxReturning(ctx, p.db, func(ctx context.Context, tx *ent.Client) (*organizationPage, error) {
		org, orgErr := tx.Organization.Query().Only(ctx)
		if orgErr != nil {
			return nil, fmt.Errorf("read organization: %w", orgErr)
		}
		page := &organizationPage{
			TenantID:   tenantID,
			Name:       org.Name,
			AccountsID: org.AuthProviderID,
			MonthStart: monthStart,
		}
		if readErr := p.readIntegrations(ctx, tx, page); readErr != nil {
			return nil, readErr
		}
		if readErr := p.readAlerts(ctx, tx, page); readErr != nil {
			return nil, readErr
		}
		if readErr := p.readOpenSituations(ctx, tx, page); readErr != nil {
			return nil, readErr
		}
		if readErr := p.readInvestigationUsage(ctx, tx, page); readErr != nil {
			return nil, readErr
		}
		jobsTx, jobsTxErr := ent.ExtractPgxTx(ent.TxFromContext(ctx))
		if jobsTxErr != nil {
			return nil, fmt.Errorf("job queue transaction: %w", jobsTxErr)
		}
		failedJobs, failedJobsErr := p.listFailedJobs(ctx, jobsTx, failedJobsOfTenant, tenantID, failedJobsLimit)
		if failedJobsErr != nil {
			return nil, fmt.Errorf("list failed jobs: %w", failedJobsErr)
		}
		page.FailedJobs = failedJobs
		return page, nil
	})
}

func (p *Panel) readIntegrations(ctx context.Context, tx *ent.Client, page *organizationPage) error {
	queryIntegrations := tx.Integration.Query().
		WithActivity().
		Order(integration.ByProvider(), integration.ByCreatedAt())
	integrations, queryErr := queryIntegrations.All(ctx)
	if queryErr != nil {
		return fmt.Errorf("list integrations: %w", queryErr)
	}
	for _, intg := range integrations {
		row := integrationRow{
			Provider:    intg.Provider,
			DisplayName: intg.DisplayName,
			InstalledAt: intg.CreatedAt,
		}
		if activity := intg.Edges.Activity; activity != nil {
			row.LastEventReceivedAt = activity.LastEventReceivedAt
			row.LastSyncedAt = activity.LastSyncedAt
		}
		page.Integrations = append(page.Integrations, row)
	}
	return nil
}

// readAlerts counts the alert notifications received this month, whether or not they were projected into alerts.
func (p *Panel) readAlerts(ctx context.Context, tx *ent.Client, page *organizationPage) error {
	queryThisMonth := tx.NormalizedEvent.Query().
		Where(normalizedevent.Kind(projections.KindAlertInstance), normalizedevent.ReceivedAtGTE(page.MonthStart))
	received, countErr := queryThisMonth.Count(ctx)
	if countErr != nil {
		return fmt.Errorf("count alert notifications: %w", countErr)
	}
	page.AlertsReceivedThisMonth = received

	queryLatest := tx.NormalizedEvent.Query().
		Where(normalizedevent.Kind(projections.KindAlertInstance)).
		Order(normalizedevent.ByReceivedAt(sql.OrderDesc()))
	latest, latestErr := queryLatest.First(ctx)
	if latestErr != nil {
		if ent.IsNotFound(latestErr) {
			return nil
		}
		return fmt.Errorf("read latest alert notification: %w", latestErr)
	}
	page.LastAlertReceivedAt = &latest.ReceivedAt
	return nil
}

// readOpenSituations counts the open situations that are raised, muted, held by their latest judgment, or
// waiting. Evaluation does not judge a muted candidate, so muting comes before its judgments.
func (p *Panel) readOpenSituations(ctx context.Context, tx *ent.Client, page *organizationPage) error {
	queryOpen := tx.Situation.Query().
		Where(situation.ClosedAtIsNil()).
		WithJudgments(func(q *ent.SituationJudgmentQuery) {
			q.Order(situationjudgment.ByJudgedAt(sql.OrderDesc()), situationjudgment.ByID(sql.OrderDesc()))
		}).
		Order(situation.ByNumber())
	open, queryErr := queryOpen.All(ctx)
	if queryErr != nil {
		return fmt.Errorf("list open situations: %w", queryErr)
	}
	for _, sit := range open {
		if sit.RaisedAt != nil {
			page.RaisedSituations++
			continue
		}
		if sit.MutedAt != nil {
			page.MutedSituations++
			continue
		}
		judgments := sit.Edges.Judgments
		if len(judgments) > 0 && judgments[0].Decision == situationjudgment.DecisionHold {
			page.HeldSituations = append(page.HeldSituations, heldSituation{
				Reference: sit.Reference(),
				Title:     sit.Title,
				Reason:    judgments[0].Explanation,
			})
			continue
		}
		page.WaitingSituations++
	}
	return nil
}

func (p *Panel) readInvestigationUsage(ctx context.Context, tx *ent.Client, page *organizationPage) error {
	queryInvestigations := tx.Investigation.Query().
		Where(investigation.CreatedAtGTE(page.MonthStart))
	investigations, countErr := queryInvestigations.Count(ctx)
	if countErr != nil {
		return fmt.Errorf("count investigations: %w", countErr)
	}
	page.InvestigationsThisMonth = investigations

	var turns []struct {
		InputTokens       int `json:"input_tokens"`
		CachedInputTokens int `json:"cached_input_tokens"`
		OutputTokens      int `json:"output_tokens"`
	}
	queryTurns := tx.AgentTurn.Query().
		Where(agentturn.CreatedAtGTE(page.MonthStart)).
		Select(agentturn.FieldInputTokens, agentturn.FieldCachedInputTokens, agentturn.FieldOutputTokens)
	if scanErr := queryTurns.Scan(ctx, &turns); scanErr != nil {
		return fmt.Errorf("read agent turn usage: %w", scanErr)
	}
	page.TurnsThisMonth = len(turns)
	for _, turn := range turns {
		page.InputTokens += turn.InputTokens
		page.CachedInputTokens += turn.CachedInputTokens
		page.OutputTokens += turn.OutputTokens
	}
	return nil
}

func (p *Panel) countTenantFailedJobs(ctx context.Context, jobsTx pgx.Tx) (map[int]int, error) {
	rows, queryErr := jobsTx.Query(ctx, failedJobsTenantFailures)
	if queryErr != nil {
		return nil, fmt.Errorf("count failed jobs by tenant: %w", queryErr)
	}
	defer rows.Close()
	counts := make(map[int]int)
	for rows.Next() {
		var tenantID, count int
		if scanErr := rows.Scan(&tenantID, &count); scanErr != nil {
			return nil, fmt.Errorf("scan failed job count: %w", scanErr)
		}
		counts[tenantID] = count
	}
	return counts, rows.Err()
}

func (p *Panel) listFailedJobs(ctx context.Context, jobsTx pgx.Tx, query string, args ...any) ([]failedJob, error) {
	rows, queryErr := jobsTx.Query(ctx, query, args...)
	if queryErr != nil {
		return nil, queryErr
	}
	defer rows.Close()
	var failed []failedJob
	for rows.Next() {
		var job failedJob
		if scanErr := rows.Scan(&job.ID, &job.Kind, &job.State, &job.Attempt, &job.At, &job.LastError); scanErr != nil {
			return nil, fmt.Errorf("scan failed job: %w", scanErr)
		}
		failed = append(failed, job)
	}
	return failed, rows.Err()
}
