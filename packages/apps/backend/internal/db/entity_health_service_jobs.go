package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/riverqueue/river"

	eha "github.com/rezible/rezible/ent/entityhealthassessment"
	ior "github.com/rezible/rezible/ent/investigationoutputreference"
	ole "github.com/rezible/rezible/ent/operationallearningevidence"
	"github.com/rezible/rezible/ent/predicate"
	provread "github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
)

const (
	// entityHealthRetention is how long assessments, and the health checks' own provider reads nothing else
	// refers to, are kept.
	entityHealthRetention = 30 * 24 * time.Hour
	// entityHealthPruneBatch bounds the rows one prune statement deletes.
	entityHealthPruneBatch = 500
	// entityHealthReadTool names the session-less provider reads health checks make.
	entityHealthReadTool = "entity_health_check"
)

func (s *EntityHealthService) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorker(river.WorkFunc(func(ctx context.Context, job *river.Job[jobs.RunEntityHealthCheck]) error {
			return s.pollCheck(ctx, job.Args, job.Attempt >= job.MaxAttempts)
		})),
		jobs.DefineWorkerFunc(s.pruneEvidence),
	}
}

// pruneEvidence deletes, in batches and in each organization holding any, the assessments recorded before
// retention, then the health checks' provider reads from before retention that nothing refers to: no assessment
// kept, investigation output or learning evidence. A citation keeps its read for as long as it exists. It finds the
// organizations as the system and prunes each under its own tenant.
func (s *EntityHealthService) pruneEvidence(ctx context.Context, _ jobs.PruneEntityHealthEvidence) error {
	cutoff := s.clock.Now().Add(-entityHealthRetention)
	client := s.db.Client(ctx)
	tenants := mapset.NewSet[int]()
	assessmentTenants, assessmentsErr := client.EntityHealthAssessment.Query().
		Where(eha.RecordedAtLT(cutoff)).
		Unique(true).
		Select(eha.FieldTenantID).
		Ints(ctx)
	if assessmentsErr != nil {
		return fmt.Errorf("query organizations with assessments past retention: %w", assessmentsErr)
	}
	tenants.Append(assessmentTenants...)
	readTenants, readsErr := client.ProviderRead.Query().
		Where(s.prunableRead(cutoff)...).
		Unique(true).
		Select(provread.FieldTenantID).
		Ints(ctx)
	if readsErr != nil {
		return fmt.Errorf("query organizations with provider reads past retention: %w", readsErr)
	}
	tenants.Append(readTenants...)

	var pruneErrs []error
	for tenantID := range tenants.Iter() {
		tenantCtx := execution.NewTenantContext(ctx, tenantID)
		if pruneErr := s.pruneTenantEvidence(tenantCtx, cutoff); pruneErr != nil {
			pruneErrs = append(pruneErrs, fmt.Errorf("prune entity health evidence of tenant %d: %w", tenantID, pruneErr))
		}
	}
	return errors.Join(pruneErrs...)
}

// pruneTenantEvidence prunes the current tenant's assessments and then its unreferenced health reads before the
// cutoff, in batches.
func (s *EntityHealthService) pruneTenantEvidence(ctx context.Context, cutoff time.Time) error {
	client := s.db.Client(ctx)
	for {
		queryAssessments := client.EntityHealthAssessment.Query().
			Where(eha.RecordedAtLT(cutoff)).
			Limit(entityHealthPruneBatch)
		assessmentIDs, queryErr := queryAssessments.IDs(ctx)
		if queryErr != nil {
			return fmt.Errorf("query assessments past retention: %w", queryErr)
		}
		if len(assessmentIDs) == 0 {
			break
		}
		if _, deleteErr := client.EntityHealthAssessment.Delete().Where(eha.IDIn(assessmentIDs...)).Exec(ctx); deleteErr != nil {
			return fmt.Errorf("delete assessments past retention: %w", deleteErr)
		}
	}
	for {
		queryReads := client.ProviderRead.Query().
			Where(s.prunableRead(cutoff)...).
			Limit(entityHealthPruneBatch)
		readIDs, queryErr := queryReads.IDs(ctx)
		if queryErr != nil {
			return fmt.Errorf("query provider reads past retention: %w", queryErr)
		}
		if len(readIDs) == 0 {
			return nil
		}
		// The references are checked again as the rows are deleted, and a citation committed meanwhile fails the
		// delete on its foreign key rather than losing its read.
		deleteReads := client.ProviderRead.Delete().
			Where(append(s.prunableRead(cutoff), provread.IDIn(readIDs...))...)
		deleted, deleteErr := deleteReads.Exec(ctx)
		if deleteErr != nil {
			return fmt.Errorf("delete provider reads past retention: %w", deleteErr)
		}
		if deleted == 0 {
			return nil
		}
	}
}

// prunableRead matches the health checks' own provider reads from before the cutoff that nothing refers to.
func (s *EntityHealthService) prunableRead(cutoff time.Time) []predicate.ProviderRead {
	return []predicate.ProviderRead{
		provread.ToolName(entityHealthReadTool),
		provread.AgentSessionIDIsNil(),
		provread.CreatedAtLT(cutoff),
		s.unreferencedRead(),
	}
}

// unreferencedRead matches provider reads no assessment, investigation output reference or learning evidence refers
// to. Ent cannot express a reference from a row of another table without an inverse edge, nor a JSONB array holding
// the row's ID, so this is NOT EXISTS subqueries; learning evidence also cites reads in cited_provider_read_ids.
func (s *EntityHealthService) unreferencedRead() predicate.ProviderRead {
	return func(selector *sql.Selector) {
		readID := selector.C(provread.FieldID)
		references := []struct{ table, column string }{
			{eha.Table, eha.FieldProviderReadID},
			{ior.Table, ior.FieldProviderReadID},
			{ole.Table, ole.FieldProviderReadID},
		}
		for _, reference := range references {
			referring := sql.Table(reference.table)
			exists := sql.Select(referring.C(reference.column)).
				From(referring).
				Where(sql.ColumnsEQ(referring.C(reference.column), readID))
			selector.Where(sql.Not(sql.Exists(exists)))
		}
		citing := sql.Table(ole.Table).As("citing_evidence")
		cites := sql.Select(citing.C(ole.FieldID)).
			From(citing).
			Where(sql.P(func(b *sql.Builder) {
				b.WriteString(citing.C(ole.FieldCitedProviderReadIds)).
					WriteString(" @> jsonb_build_array(").
					WriteString(readID).
					WriteString(")")
			}))
		selector.Where(sql.Not(sql.Exists(cites)))
	}
}
