package db

import (
	"context"
	"fmt"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/errs"

	ke "github.com/rezible/rezible/ent/knowledgeevidence"
	ol "github.com/rezible/rezible/ent/operationallearning"
	provread "github.com/rezible/rezible/ent/providerread"
	sitobs "github.com/rezible/rezible/ent/situationobservation"
	wch "github.com/rezible/rezible/ent/watch"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	wfd "github.com/rezible/rezible/ent/watchfinding"
)

// citationScope is what an agent output may cite beyond the tenant's knowledge evidence and operational
// learnings: provider reads of its own agent session, session-less provider reads that a watch check result links
// to one of its situations, and the situations and changes of a single-shot run's evidence.
type citationScope struct {
	agentSessionID uuid.UUID
	situationIDs   []uuid.UUID
	// citableSituationIDs and citableChangePointIDs are the situations and changes the output may cite itself;
	// nil cites none.
	citableSituationIDs   mapset.Set[uuid.UUID]
	citableChangePointIDs mapset.Set[uuid.UUID]
}

// resolvedCitations is what the cited IDs resolved to, by kind. Knowledge evidence loads its subject alias.
type resolvedCitations struct {
	providerReads  []*ent.ProviderRead
	evidence       []*ent.KnowledgeEvidence
	learnings      []*ent.OperationalLearning
	situationIDs   []uuid.UUID
	changePointIDs []uuid.UUID
}

// citationValidator checks the citations of every agent output, whether an investigation's or a single-shot
// run's. Each resolver accepts the IDs of its kind of reference, rejects any the scope cannot cite, adds the rest
// to the resolved citations and returns their IDs.
type citationValidator struct {
	db rez.Database
}

func newCitationValidator(db rez.Database) *citationValidator {
	return &citationValidator{db: db}
}

// watchCheckResultReads links a watch's reads to situations: a read is linked to a situation when a check result
// filled from it belongs to a watch whose finding the situation observes.
func (v *citationValidator) watchCheckResultReads(ctx context.Context, readIDs, situationIDs []uuid.UUID) (mapset.Set[uuid.UUID], error) {
	queryBuckets := v.db.Client(ctx).WatchCheckResult.Query().
		Where(
			wcr.ProviderReadIDIn(readIDs...),
			wcr.HasWatchWith(wch.HasFindingWith(wfd.HasSituationObservationsWith(sitobs.SituationIDIn(situationIDs...)))),
		).
		Select(wcr.FieldProviderReadID)
	buckets, queryErr := queryBuckets.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query watch buckets of cited reads: %w", queryErr)
	}
	linked := mapset.NewSet[uuid.UUID]()
	for _, bucket := range buckets {
		if bucket.ProviderReadID != nil {
			linked.Add(*bucket.ProviderReadID)
		}
	}
	return linked, nil
}

// resolve resolves every cited ID to a reference the scope can cite, or rejects the citations as invalid
// input.
func (v *citationValidator) resolve(ctx context.Context, scope citationScope, ids []uuid.UUID) (*resolvedCitations, error) {
	resolved := &resolvedCitations{}
	readIDs, readsErr := v.resolveProviderReads(ctx, scope, ids, resolved)
	if readsErr != nil {
		return nil, readsErr
	}
	remaining := withoutIDs(ids, readIDs)
	evidenceIDs, evidenceErr := v.resolveKnowledgeEvidence(ctx, remaining, resolved)
	if evidenceErr != nil {
		return nil, evidenceErr
	}
	remaining = withoutIDs(remaining, evidenceIDs)
	learningIDs, learningsErr := v.resolveOperationalLearnings(ctx, remaining, resolved)
	if learningsErr != nil {
		return nil, learningsErr
	}
	remaining = withoutIDs(remaining, learningIDs)
	remaining = withoutIDs(remaining, v.resolveScopedRecords(scope, remaining, resolved))
	if len(remaining) > 0 {
		return nil, fmt.Errorf("%w: %s is not knowledge evidence, a provider read, an operational learning or another record that this output can cite", errs.ErrInvalidInput, remaining[0])
	}
	return resolved, nil
}

// withoutIDs returns the IDs among ids that are not in found, in order.
func withoutIDs(ids []uuid.UUID, found mapset.Set[uuid.UUID]) []uuid.UUID {
	rest := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !found.Contains(id) {
			rest = append(rest, id)
		}
	}
	return rest
}

// resolveProviderReads accepts succeeded reads of the scope's agent session, and session-less reads that a watch
// check result links to one of the scope's situations. A read of another session, or an unlinked
// session-less read, is rejected.
func (v *citationValidator) resolveProviderReads(ctx context.Context, scope citationScope, ids []uuid.UUID, resolved *resolvedCitations) (mapset.Set[uuid.UUID], error) {
	queryReads := v.db.Client(ctx).ProviderRead.Query().
		Where(provread.IDIn(ids...))
	reads, readsErr := queryReads.All(ctx)
	if readsErr != nil {
		return nil, fmt.Errorf("load cited provider reads: %w", readsErr)
	}
	found := mapset.NewSet[uuid.UUID]()
	var sessionless []uuid.UUID
	for _, read := range reads {
		if read.AgentSessionID == nil {
			sessionless = append(sessionless, read.ID)
		} else if *read.AgentSessionID != scope.agentSessionID {
			return nil, fmt.Errorf("%w: provider read %s was made by another agent session", errs.ErrInvalidInput, read.ID)
		}
		if read.Status != provread.StatusSucceeded {
			return nil, fmt.Errorf("%w: provider read %s has status %s, so it cannot be cited; cite only provider reads that returned a result", errs.ErrInvalidInput, read.ID, read.Status)
		}
		found.Add(read.ID)
	}
	if len(sessionless) > 0 {
		owned := mapset.NewSet[uuid.UUID]()
		if len(scope.situationIDs) > 0 {
			linked, linkErr := v.watchCheckResultReads(ctx, sessionless, scope.situationIDs)
			if linkErr != nil {
				return nil, fmt.Errorf("load owners of cited provider reads: %w", linkErr)
			}
			owned = linked
		}
		for _, id := range sessionless {
			if !owned.Contains(id) {
				return nil, fmt.Errorf("%w: provider read %s is not linked to a situation of this output", errs.ErrInvalidInput, id)
			}
		}
	}
	resolved.providerReads = append(resolved.providerReads, reads...)
	return found, nil
}

// resolveKnowledgeEvidence accepts any knowledge evidence of the tenant.
func (v *citationValidator) resolveKnowledgeEvidence(ctx context.Context, ids []uuid.UUID, resolved *resolvedCitations) (mapset.Set[uuid.UUID], error) {
	queryEvidence := v.db.Client(ctx).KnowledgeEvidence.Query().
		Where(ke.IDIn(ids...)).
		WithSubjectAlias()
	evidence, evidenceErr := queryEvidence.All(ctx)
	if evidenceErr != nil {
		return nil, fmt.Errorf("load cited evidence: %w", evidenceErr)
	}
	found := mapset.NewSet[uuid.UUID]()
	for _, item := range evidence {
		found.Add(item.ID)
	}
	resolved.evidence = append(resolved.evidence, evidence...)
	return found, nil
}

// resolveOperationalLearnings accepts any operational learning of the tenant, whatever its status: a citation
// pins the exact text it cited.
func (v *citationValidator) resolveOperationalLearnings(ctx context.Context, ids []uuid.UUID, resolved *resolvedCitations) (mapset.Set[uuid.UUID], error) {
	queryLearnings := v.db.Client(ctx).OperationalLearning.Query().
		Where(ol.IDIn(ids...))
	learnings, learningsErr := queryLearnings.All(ctx)
	if learningsErr != nil {
		return nil, fmt.Errorf("load cited operational learnings: %w", learningsErr)
	}
	found := mapset.NewSet[uuid.UUID]()
	for _, learning := range learnings {
		found.Add(learning.ID)
	}
	resolved.learnings = append(resolved.learnings, learnings...)
	return found, nil
}

// resolveScopedRecords accepts the situations and changes the scope names as citable.
func (v *citationValidator) resolveScopedRecords(scope citationScope, ids []uuid.UUID, resolved *resolvedCitations) mapset.Set[uuid.UUID] {
	found := mapset.NewSet[uuid.UUID]()
	for _, id := range ids {
		switch {
		case scope.citableSituationIDs != nil && scope.citableSituationIDs.Contains(id):
			resolved.situationIDs = append(resolved.situationIDs, id)
		case scope.citableChangePointIDs != nil && scope.citableChangePointIDs.Contains(id):
			resolved.changePointIDs = append(resolved.changePointIDs, id)
		default:
			continue
		}
		found.Add(id)
	}
	return found
}
