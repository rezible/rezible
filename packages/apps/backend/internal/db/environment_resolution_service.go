package db

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/environment"
	"github.com/rezible/rezible/ent/integration"
	intgactivity "github.com/rezible/rezible/ent/integrationactivity"
	unresolvedalias "github.com/rezible/rezible/ent/unresolvedenvironmentalias"
	"github.com/rezible/rezible/pkg/projections"
)

// maxUnresolvedAliases is how many distinct unresolved values an installation keeps, the most recently seen.
// The installation's activity counts every unresolved event, so the cap loses no count.
const maxUnresolvedAliases = 50

// maxEnvironmentAliasLength bounds an alias value and a stored unresolved value, as the schema does.
const maxEnvironmentAliasLength = 255

// EnvironmentResolutionService resolves the environment scopes installations' events report to the
// organization's environments through their aliases, and records the values that name none.
type EnvironmentResolutionService struct {
	db    rez.Database
	clock rez.Clock
}

func NewEnvironmentResolutionService(db rez.Database, clock rez.Clock) *EnvironmentResolutionService {
	return &EnvironmentResolutionService{db: db, clock: clock}
}

func (s *EnvironmentResolutionService) ResolveEnvironmentScopes(ctx context.Context, integrationID uuid.UUID, reported []rez.ReportedEnvironmentScope) ([]rez.EventEnvironmentScope, error) {
	if len(reported) == 0 {
		return nil, nil
	}
	resolver, loadErr := s.loadResolver(ctx, integrationID)
	if loadErr != nil {
		return nil, loadErr
	}

	envScopes := make([]rez.EventEnvironmentScope, len(reported))
	unresolved := &unresolvedValues{}
	for i, reportedScope := range reported {
		envScopes[i] = resolver.resolve(reportedScope, unresolved)
	}
	if recordErr := s.recordUnresolved(ctx, integrationID, unresolved); recordErr != nil {
		return nil, fmt.Errorf("record unresolved environment values: %w", recordErr)
	}
	return envScopes, nil
}

func (s *EnvironmentResolutionService) loadResolver(ctx context.Context, integrationID uuid.UUID) (*environmentResolver, error) {
	client := s.db.Client(ctx)
	// Archiving a segment deletes its aliases, so every alias loaded names an active environment or segment.
	environments, environmentsErr := client.Environment.Query().
		Where(environment.ArchivedAtIsNil()).
		WithAliases().
		All(ctx)
	if environmentsErr != nil {
		return nil, fmt.Errorf("query environments: %w", environmentsErr)
	}
	resolver := &environmentResolver{
		byID:      make(map[uuid.UUID]*ent.Environment, len(environments)),
		byAlias:   map[string]*ent.Environment{},
		segmentBy: map[uuid.UUID]map[string]uuid.UUID{},
	}
	for _, env := range environments {
		resolver.byID[env.ID] = env
		segments := map[string]uuid.UUID{}
		for _, alias := range env.Edges.Aliases {
			if alias.EnvironmentSegmentID == nil {
				resolver.byAlias[alias.Value] = env
			} else {
				segments[alias.Value] = *alias.EnvironmentSegmentID
			}
		}
		resolver.segmentBy[env.ID] = segments
	}

	queryIntegration := client.Integration.Query().
		Where(integration.ID(integrationID)).
		Select(integration.FieldDefaultEnvironmentID)
	installed, getErr := queryIntegration.Only(ctx)
	if getErr != nil {
		return nil, fmt.Errorf("get integration: %w", getErr)
	}
	if installed.DefaultEnvironmentID != nil {
		resolver.fallback = resolver.byID[*installed.DefaultEnvironmentID]
	}
	return resolver, nil
}

// recordUnresolved counts every event that resolved to no environment on the installation's activity, upserts
// one row per distinct unresolved value, at most maxUnresolvedAliases of them with the values already stored
// first, and keeps the installation's most recently seen rows within the cap.
func (s *EnvironmentResolutionService) recordUnresolved(ctx context.Context, integrationID uuid.UUID, unresolved *unresolvedValues) error {
	if len(unresolved.distinct) == 0 {
		return nil
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// Share-locking target environments first keeps the same lock order as ArchiveEnvironment (which locks
		// the environment for update) and drops segment misses whose environment was archived concurrently.
		envIDs := unresolved.environmentIDs()
		if len(envIDs) > 0 {
			lockActive := tx.Environment.Query().
				Where(environment.IDIn(envIDs...), environment.ArchivedAtIsNil()).
				Order(environment.ByID()).
				ForShare()
			activeIDs, activeErr := lockActive.IDs(ctx)
			if activeErr != nil {
				return fmt.Errorf("lock active environments: %w", activeErr)
			}
			unresolved.keepEnvironments(mapset.NewThreadUnsafeSet(activeIDs...))
		}
		if len(unresolved.distinct) == 0 && unresolved.events == 0 {
			return nil
		}

		// Serializing unresolved updates per installation keeps concurrent deliveries from racing on last_seen_at
		// or evicting each other's rows past the cap.
		if lockErr := s.db.AcquireTxLocks(ctx, "unresolved_environment_aliases", integrationID.String()); lockErr != nil {
			return fmt.Errorf("lock unresolved environment aliases: %w", lockErr)
		}
		if unresolved.events > 0 {
			countEvents := tx.IntegrationActivity.Create().
				SetIntegrationID(integrationID).
				SetUnresolvedEnvironmentEvents(unresolved.events).
				OnConflictColumns(intgactivity.FieldIntegrationID).
				AddUnresolvedEnvironmentEvents(unresolved.events)
			if countErr := countEvents.Exec(ctx); countErr != nil {
				return fmt.Errorf("count unresolved events: %w", countErr)
			}
		}
		// Sampled under the lock, so a delivery recorded later never moves a row's last seen time back.
		now := s.clock.Now()

		queryStored := tx.UnresolvedEnvironmentAlias.Query().
			Where(unresolvedalias.IntegrationID(integrationID))
		stored, storedErr := queryStored.All(ctx)
		if storedErr != nil {
			return fmt.Errorf("query stored unresolved values: %w", storedErr)
		}
		for _, value := range unresolved.capped(stored) {
			createValue := tx.UnresolvedEnvironmentAlias.Create().
				SetIntegrationID(integrationID).
				SetNillableEnvironmentID(value.key.environmentID()).
				SetValue(value.key.value).
				SetSample(value.sample).
				SetCount(value.count).
				SetLastSeenAt(now)
			upsertValue := createValue.OnConflict(s.unresolvedConflict(value.key)...).
				Update(func(u *ent.UnresolvedEnvironmentAliasUpsert) {
					u.AddCount(value.count).
						UpdateSample().
						UpdateLastSeenAt()
				})
			if upsertErr := upsertValue.Exec(ctx); upsertErr != nil {
				return fmt.Errorf("upsert unresolved value: %w", upsertErr)
			}
		}

		queryEvicted := tx.UnresolvedEnvironmentAlias.Query().
			Where(unresolvedalias.IntegrationID(integrationID)).
			Order(unresolvedalias.ByLastSeenAt(sql.OrderDesc()), unresolvedalias.ByID(sql.OrderDesc())).
			Offset(maxUnresolvedAliases)
		evicted, evictedErr := queryEvicted.IDs(ctx)
		if evictedErr != nil {
			return fmt.Errorf("query unresolved values over the cap: %w", evictedErr)
		}
		if len(evicted) > 0 {
			deleteEvicted := tx.UnresolvedEnvironmentAlias.Delete().
				Where(unresolvedalias.IDIn(evicted...))
			if _, deleteErr := deleteEvicted.Exec(ctx); deleteErr != nil {
				return fmt.Errorf("delete unresolved values over the cap: %w", deleteErr)
			}
		}
		return nil
	})
}

// unresolvedConflict names the partial unique index the value's row is unique in: environment values by
// integration and value, segment values by integration, environment and value.
func (s *EnvironmentResolutionService) unresolvedConflict(key unresolvedKey) []sql.ConflictOption {
	if key.environment == uuid.Nil {
		return []sql.ConflictOption{
			sql.ConflictColumns(unresolvedalias.FieldIntegrationID, unresolvedalias.FieldValue),
			sql.ConflictWhere(sql.IsNull(unresolvedalias.FieldEnvironmentID)),
		}
	}
	return []sql.ConflictOption{
		sql.ConflictColumns(unresolvedalias.FieldIntegrationID, unresolvedalias.FieldEnvironmentID, unresolvedalias.FieldValue),
		sql.ConflictWhere(sql.NotNull(unresolvedalias.FieldEnvironmentID)),
	}
}

// environmentResolver is what an installation's reported environment scopes resolve with: the organization's
// active environments and segments by alias, and the installation's default.
type environmentResolver struct {
	// fallback is the installation's default environment, nil when it has none.
	fallback *ent.Environment
	byID     map[uuid.UUID]*ent.Environment
	byAlias  map[string]*ent.Environment
	// segmentBy holds, by environment, its segments by alias.
	segmentBy map[uuid.UUID]map[string]uuid.UUID
}

// resolve resolves a reported environment scope, adding the values that named nothing to unresolved.
//
// The environment value resolves to the environment it is an alias of; one that normalizes to nothing, or is
// too long to be an alias, is invalid and resolves to nothing. With no environment value the installation's
// default applies. The segment is then the first candidate, the reported segment values in order followed by
// the environment value, that is an alias of a segment in the environment. Each segment value tried before it
// that named nothing is unresolved; the environment value tried as a segment never is.
func (r *environmentResolver) resolve(reported rez.ReportedEnvironmentScope, unresolved *unresolvedValues) rez.EventEnvironmentScope {
	reported.Environment = strings.TrimSpace(reported.Environment)
	var segmentValues []string
	for _, value := range reported.Segments {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			segmentValues = append(segmentValues, trimmed)
		}
	}
	reported.Segments = segmentValues
	envScope := rez.EventEnvironmentScope{Reported: reported}

	var env *ent.Environment
	environmentValue := ""
	if reported.Environment == "" {
		env = r.fallback
	} else {
		environmentValue = r.aliasValue(reported.Environment)
		if environmentValue != "" {
			env = r.byAlias[environmentValue]
		}
	}
	if env == nil {
		unresolved.addEnvironment(environmentValue, truncateSample(reported.Environment))
		return envScope
	}

	resolved := &rez.ResolvedEnvironmentScope{
		EnvironmentID: env.ID,
		WatchMode:     env.WatchMode,
	}
	envScope.Resolved = resolved

	segments := r.segmentBy[env.ID]
	for _, reportedValue := range reported.Segments {
		value := r.aliasValue(reportedValue)
		if value == "" {
			continue
		}
		if segmentID, found := segments[value]; found {
			resolved.EnvironmentSegmentID = &segmentID
			return envScope
		}
		unresolved.addSegment(env.ID, value, truncateSample(reportedValue))
	}
	if segmentID, found := segments[environmentValue]; found && environmentValue != "" {
		resolved.EnvironmentSegmentID = &segmentID
	}
	return envScope
}

// aliasValue normalizes a reported value as aliases are, empty when it could not be one.
func (r *environmentResolver) aliasValue(reported string) string {
	value := projections.NormalizeString(reported)
	if len(value) > maxEnvironmentAliasLength {
		return ""
	}
	return value
}

// truncateSample cuts a value for display to at most maxEnvironmentAliasLength bytes, on a character boundary.
func truncateSample(value string) string {
	if len(value) <= maxEnvironmentAliasLength {
		return value
	}
	end := maxEnvironmentAliasLength
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

// unresolvedKey identifies an unresolved value as its stored row does: environment is uuid.Nil for an
// environment value.
type unresolvedKey struct {
	environment uuid.UUID
	value       string
}

func (k unresolvedKey) environmentID() *uuid.UUID {
	if k.environment == uuid.Nil {
		return nil
	}
	return &k.environment
}

type unresolvedValue struct {
	key    unresolvedKey
	sample string
	count  int
}

// unresolvedValues collects one resolution's unresolved values: its distinct values in the order first seen,
// with the count of every event that resolved to no environment.
type unresolvedValues struct {
	distinct []*unresolvedValue
	byKey    map[unresolvedKey]*unresolvedValue
	events   int
}

func (u *unresolvedValues) addEnvironment(value, sample string) {
	u.events++
	u.add(unresolvedKey{value: value}, sample)
}

func (u *unresolvedValues) addSegment(environmentID uuid.UUID, value, sample string) {
	u.add(unresolvedKey{environment: environmentID, value: value}, sample)
}

func (u *unresolvedValues) environmentIDs() []uuid.UUID {
	ids := mapset.NewThreadUnsafeSet[uuid.UUID]()
	for _, value := range u.distinct {
		if value.key.environment != uuid.Nil {
			ids.Add(value.key.environment)
		}
	}
	return ids.ToSlice()
}

func (u *unresolvedValues) keepEnvironments(active mapset.Set[uuid.UUID]) {
	kept := u.distinct[:0]
	for _, value := range u.distinct {
		if value.key.environment == uuid.Nil || active.Contains(value.key.environment) {
			kept = append(kept, value)
		}
	}
	u.distinct = kept
}

func (u *unresolvedValues) add(key unresolvedKey, sample string) {
	if seen, ok := u.byKey[key]; ok {
		seen.count++
		seen.sample = sample
		return
	}
	if u.byKey == nil {
		u.byKey = map[unresolvedKey]*unresolvedValue{}
	}
	value := &unresolvedValue{key: key, sample: sample, count: 1}
	u.byKey[key] = value
	u.distinct = append(u.distinct, value)
}

// capped returns at most maxUnresolvedAliases of the distinct values to record: those already stored first, so
// a stored value seen again is always counted, then new values in the order first seen.
func (u *unresolvedValues) capped(stored []*ent.UnresolvedEnvironmentAlias) []*unresolvedValue {
	storedKeys := mapset.NewThreadUnsafeSetWithSize[unresolvedKey](len(stored))
	for _, row := range stored {
		key := unresolvedKey{value: row.Value}
		if row.EnvironmentID != nil {
			key.environment = *row.EnvironmentID
		}
		storedKeys.Add(key)
	}
	ordered := make([]*unresolvedValue, 0, len(u.distinct))
	for _, value := range u.distinct {
		if storedKeys.Contains(value.key) {
			ordered = append(ordered, value)
		}
	}
	for _, value := range u.distinct {
		if !storedKeys.Contains(value.key) {
			ordered = append(ordered, value)
		}
	}
	return ordered[:min(len(ordered), maxUnresolvedAliases)]
}
