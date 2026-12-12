package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	cp "github.com/rezible/rezible/ent/changepoint"
	cpi "github.com/rezible/rezible/ent/changepointinvolvement"
	"github.com/rezible/rezible/ent/environment"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/watches"
)

type AutoWatchDefinitionService struct {
	db           rez.Database
	clock        rez.Clock
	integrations rez.InstalledIntegrationGetter
}

var _ rez.AutoWatchDefinitionService = (*AutoWatchDefinitionService)(nil)

func NewAutoWatchDefinitionService(db rez.Database, clock rez.Clock, integrations rez.InstalledIntegrationGetter) *AutoWatchDefinitionService {
	return &AutoWatchDefinitionService{db: db, clock: clock, integrations: integrations}
}

func (s *AutoWatchDefinitionService) withEdges(query *ent.AutoWatchDefinitionQuery) *ent.AutoWatchDefinitionQuery {
	return query.
		WithEnvironment().
		WithObservationSource()
}

func (s *AutoWatchDefinitionService) ListAutoWatchDefinitions(ctx context.Context, params rez.ListAutoWatchDefinitionsParams) ([]*ent.AutoWatchDefinition, error) {
	client := s.db.Client(ctx)
	query := client.AutoWatchDefinition.Query().
		Order(awd.ByDisabledAt(sql.OrderNullsFirst()), awd.ByCreatedAt(sql.OrderDesc()), awd.ByID())
	if params.EntityID != nil {
		entityID, canonicalErr := ent.CanonicalKnowledgeEntityID(ctx, client, *params.EntityID)
		if canonicalErr != nil {
			return nil, fmt.Errorf("resolve entity: %w", canonicalErr)
		}
		query.Where(awd.KnowledgeEntityID(entityID))
	}
	if params.EnvironmentID != nil {
		query.Where(awd.EnvironmentID(*params.EnvironmentID))
	}
	return s.withEdges(query).All(ctx)
}

func (s *AutoWatchDefinitionService) GetAutoWatchDefinition(ctx context.Context, id uuid.UUID) (*ent.AutoWatchDefinition, error) {
	query := s.db.Client(ctx).AutoWatchDefinition.Query().
		Where(awd.ID(id))
	return s.withEdges(query).Only(ctx)
}

func (s *AutoWatchDefinitionService) CreateAutoWatchDefinition(ctx context.Context, params rez.CreateAutoWatchDefinitionParams) (*ent.AutoWatchDefinition, error) {
	title := strings.TrimSpace(params.Title)
	check, validateErr := s.validate(title, params.Scope, params.Check)
	if validateErr != nil {
		return nil, validateErr
	}
	if _, _, readerErr := s.metricsReader(ctx, check.ProviderRead.IntegrationID); readerErr != nil {
		return nil, readerErr
	}

	created, createErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.AutoWatchDefinition, error) {
		scope, scopeErr := watchScopeLock{tx: tx, watchedEnvironment: true}.lock(ctx, params.Scope)
		if scopeErr != nil {
			return nil, scopeErr
		}
		createDefinition := tx.AutoWatchDefinition.Create().
			SetNillableEnvironmentID(scope.EnvironmentID).
			SetNillableKnowledgeEntityID(scope.EntityID).
			SetTitle(title).
			SetReasoning(strings.TrimSpace(params.Reasoning)).
			SetCheck(check)
		definition, saveErr := createDefinition.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("create auto watch definition: %w", saveErr)
		}
		createSource := tx.ObservationSource.Create().
			SetAutoWatchDefinitionID(definition.ID)
		if sourceErr := createSource.Exec(ctx); sourceErr != nil {
			return nil, fmt.Errorf("create observation source: %w", sourceErr)
		}
		return definition, nil
	})
	if createErr != nil {
		return nil, createErr
	}
	return s.verify(ctx, created)
}

func (s *AutoWatchDefinitionService) UpdateAutoWatchDefinition(ctx context.Context, id uuid.UUID, params rez.UpdateAutoWatchDefinitionParams) (*ent.AutoWatchDefinition, error) {
	title := strings.TrimSpace(params.Title)
	check, validateErr := s.validate(title, params.Scope, params.Check)
	if validateErr != nil {
		return nil, validateErr
	}
	if _, _, readerErr := s.metricsReader(ctx, check.ProviderRead.IntegrationID); readerErr != nil {
		return nil, readerErr
	}
	updated, updateErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.AutoWatchDefinition, error) {
		// Archiving an environment locks it before disabling the definitions scoped to it, and a merge locks an
		// entity before re-pointing the definitions scoped to it, so the new scope's environment and entity are
		// locked before the definition is.
		scope, scopeErr := watchScopeLock{tx: tx, watchedEnvironment: true}.lock(ctx, params.Scope)
		if scopeErr != nil {
			return nil, scopeErr
		}
		// The lock orders the edit after any verification saving its result, and with a deployment creating the
		// definition's watch, which checks the scope and check it matched under the same lock.
		lockDefinition := tx.AutoWatchDefinition.Query().
			Where(awd.ID(id), awd.DisabledAtIsNil()).
			ForUpdate()
		definition, lockErr := lockDefinition.Only(ctx)
		if lockErr != nil {
			if ent.IsNotFound(lockErr) {
				return nil, errs.New(errs.CodeNotFound, "The auto watch definition does not exist or is disabled.")
			}
			return nil, fmt.Errorf("lock auto watch definition: %w", lockErr)
		}
		update := tx.AutoWatchDefinition.UpdateOne(definition).
			SetTitle(title).
			SetReasoning(strings.TrimSpace(params.Reasoning)).
			SetCheck(check).
			AddCheckRevision(1).
			ClearVerification().
			ClearVerifiedAt()
		if scope.EnvironmentID != nil {
			update.SetEnvironmentID(*scope.EnvironmentID)
		} else {
			update.ClearEnvironmentID()
		}
		if scope.EntityID != nil {
			update.SetKnowledgeEntityID(*scope.EntityID)
		} else {
			update.ClearKnowledgeEntityID()
		}
		updated, updateErr := update.Save(ctx)
		if updateErr != nil {
			return nil, fmt.Errorf("update auto watch definition: %w", updateErr)
		}
		return updated, nil
	})
	if updateErr != nil {
		return nil, updateErr
	}
	return s.verify(ctx, updated)
}

func (s *AutoWatchDefinitionService) SetAutoWatchDefinitionMode(ctx context.Context, id uuid.UUID, mode awd.Mode) (*ent.AutoWatchDefinition, error) {
	if modeErr := awd.ModeValidator(mode); modeErr != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrInvalidInput, modeErr)
	}
	if !execution.GetContext(ctx).HasScope(execution.ScopeOrganizationManage) {
		return nil, errs.New(errs.CodeForbidden, "Only an admin can change an auto watch definition's mode.")
	}
	updated, updateErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.AutoWatchDefinition, error) {
		// The lock orders the switch with a watch's check deciding, from the definition's mode, whether its finding
		// may open a situation.
		lockDefinition := tx.AutoWatchDefinition.Query().
			Where(awd.ID(id), awd.DisabledAtIsNil()).
			ForUpdate()
		definition, lockErr := lockDefinition.Only(ctx)
		if lockErr != nil {
			if ent.IsNotFound(lockErr) {
				return nil, errs.New(errs.CodeNotFound, "The auto watch definition does not exist or is disabled.")
			}
			return nil, fmt.Errorf("lock auto watch definition: %w", lockErr)
		}
		if definition.Mode == mode {
			return definition, nil
		}
		if mode == awd.ModeNoticesEnabled && definition.VerifiedAt == nil {
			return nil, errs.New(errs.CodeConflict, "Verify the auto watch definition before enabling notices.")
		}
		return tx.AutoWatchDefinition.UpdateOne(definition).
			SetMode(mode).
			Save(ctx)
	})
	if updateErr != nil {
		return nil, updateErr
	}
	return s.GetAutoWatchDefinition(ctx, updated.ID)
}

func (s *AutoWatchDefinitionService) SetAutoWatchDefinitionEnabled(ctx context.Context, id uuid.UUID, enabled bool) (*ent.AutoWatchDefinition, error) {
	if !execution.GetContext(ctx).HasScope(execution.ScopeOrganizationManage) {
		return nil, errs.New(errs.CodeForbidden, "Only an admin can disable or enable an auto watch definition.")
	}
	switchErr := s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// checked is the definition as read when enabling share-locked its scope's environment.
		var checked *ent.AutoWatchDefinition
		if enabled {
			// Archiving an environment locks it before disabling the definitions scoped to it. Enabling
			// share-locks the scope's environment before locking the definition, so an archived environment's
			// definition stays disabled.
			current, getErr := tx.AutoWatchDefinition.Get(ctx, id)
			if getErr != nil {
				if ent.IsNotFound(getErr) {
					return errs.New(errs.CodeNotFound, "The auto watch definition does not exist.")
				}
				return fmt.Errorf("get auto watch definition: %w", getErr)
			}
			if environmentID := current.EnvironmentID; environmentID != nil {
				scopeLock := watchScopeLock{tx: tx, watchedEnvironment: true}
				if environmentErr := scopeLock.lockEnvironment(ctx, *environmentID); environmentErr != nil {
					return environmentErr
				}
			}
			checked = current
		}
		// The lock orders the switch with a watch's check deciding, from the definition, whether its finding may
		// open a situation, and with edits of the definition.
		lockDefinition := tx.AutoWatchDefinition.Query().
			Where(awd.ID(id)).
			ForUpdate()
		definition, lockErr := lockDefinition.Only(ctx)
		if lockErr != nil {
			if ent.IsNotFound(lockErr) {
				return errs.New(errs.CodeNotFound, "The auto watch definition does not exist.")
			}
			return fmt.Errorf("lock auto watch definition: %w", lockErr)
		}
		if enabled == (definition.DisabledAt == nil) {
			return nil
		}
		if !enabled {
			return watchDisabling{tx: tx, at: s.clock.Now()}.disable(ctx, awd.ID(definition.ID))
		}
		if !s.sameScope(definition, checked) {
			return errs.New(errs.CodeConflict, "The auto watch definition's scope changed meanwhile. Reload it and try again.")
		}
		if enableErr := tx.AutoWatchDefinition.UpdateOne(definition).ClearDisabledAt().Exec(ctx); enableErr != nil {
			return fmt.Errorf("enable auto watch definition: %w", enableErr)
		}
		return nil
	})
	if switchErr != nil {
		return nil, switchErr
	}
	return s.GetAutoWatchDefinition(ctx, id)
}

// watchDisabling disables definitions at one time. A disabled definition creates no watches, its watches' new
// findings open nothing, and it keeps its observation source for the observations that refer to it.
type watchDisabling struct {
	tx *ent.Client
	at time.Time
}

// disable disables the active definitions matching where.
func (d watchDisabling) disable(ctx context.Context, where ...predicate.AutoWatchDefinition) error {
	return d.tx.AutoWatchDefinition.Update().
		Where(append(where, awd.DisabledAtIsNil())...).
		SetDisabledAt(d.at).
		Exec(ctx)
}

func (s *AutoWatchDefinitionService) VerifyAutoWatchDefinition(ctx context.Context, id uuid.UUID) (*ent.AutoWatchDefinition, error) {
	queryDefinition := s.db.Client(ctx).AutoWatchDefinition.Query().
		Where(awd.ID(id), awd.DisabledAtIsNil())
	definition, queryErr := queryDefinition.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, errs.New(errs.CodeNotFound, "The auto watch definition does not exist or is disabled.")
		}
		return nil, fmt.Errorf("get auto watch definition: %w", queryErr)
	}
	return s.verify(ctx, definition)
}

// verify checks the definition's check against its installation's current datasource outside any transaction,
// then stores the result unless the definition was edited or disabled meanwhile. It returns the definition as
// stored.
func (s *AutoWatchDefinitionService) verify(ctx context.Context, definition *ent.AutoWatchDefinition) (*ent.AutoWatchDefinition, error) {
	read := *definition.Check.ProviderRead
	reader, _, readerErr := s.metricsReader(ctx, read.IntegrationID)
	if readerErr != nil {
		return nil, readerErr
	}
	result, verifyErr := s.verifyRead(ctx, reader, read)
	if verifyErr != nil {
		return nil, verifyErr
	}

	saveResult := s.db.Client(ctx).AutoWatchDefinition.Update().
		Where(awd.ID(definition.ID), awd.CheckRevision(definition.CheckRevision), awd.DisabledAtIsNil()).
		SetVerification(*result)
	if result.Verified() {
		saveResult.SetVerifiedAt(s.clock.Now())
	} else {
		saveResult.ClearVerifiedAt()
	}
	if saveErr := saveResult.Exec(ctx); saveErr != nil {
		return nil, fmt.Errorf("save watch verification: %w", saveErr)
	}
	return s.GetAutoWatchDefinition(ctx, definition.ID)
}

// verifyRead checks a provider read with its installation's reader, against its current datasource, over the last
// hour.
func (s *AutoWatchDefinitionService) verifyRead(ctx context.Context, reader integrations.WatchMetricReader, read schematypes.WatchProviderReadCheck) (*schematypes.WatchVerification, error) {
	params := integrations.WatchMetricVerifyParams{
		Definition: *read.ErrorRatio,
		End:        s.clock.Now(),
	}
	verification, verifyErr := reader.VerifyWatchMetric(ctx, params)
	if verifyErr != nil {
		return nil, fmt.Errorf("verify watch metric: %w", verifyErr)
	}
	if verification.ReadErr != nil {
		slog.WarnContext(ctx, "watch verification read failed",
			"integration_id", read.IntegrationID, "error", verification.ReadErr)
	}
	return &verification.Result, nil
}

func (s *AutoWatchDefinitionService) ResolveWatchCheck(ctx context.Context, check schematypes.WatchCheckConfig) (schematypes.WatchCheckConfig, error) {
	if validateErr := watches.ValidateCheckConfig(check); validateErr != nil {
		return check, validateErr
	}
	unresolved := watches.DefinitionCheck(check)
	read := *unresolved.ProviderRead
	reader, datasource, readerErr := s.metricsReader(ctx, read.IntegrationID)
	if readerErr != nil {
		return check, readerErr
	}
	result, verifyErr := s.verifyRead(ctx, reader, read)
	if verifyErr != nil {
		return check, verifyErr
	}
	if !result.Verified() {
		return check, errs.New(errs.CodeInvalidInput, "The check's read did not verify against its installation's data source.")
	}
	return watches.WatchCheck(unresolved, datasource, rez.WatchReadEligible), nil
}

// metricsReader is the installation's watch metric reader, with the datasource it reads watch metrics from now.
func (s *AutoWatchDefinitionService) metricsReader(ctx context.Context, integrationID uuid.UUID) (integrations.WatchMetricReader, string, error) {
	reader, lookupErr := integrations.LookupInstallationAs[integrations.WatchMetricReader](ctx, s.integrations, integrationID)
	if errors.Is(lookupErr, errs.ErrNotFound) {
		return nil, "", errs.Wrap(lookupErr, errs.CodeInvalidInput, "The watch's metrics installation was removed. Choose another.")
	}
	if lookupErr != nil {
		return nil, "", errs.Wrap(lookupErr, errs.CodeInvalidInput, "The installation cannot read watch metrics.")
	}
	datasource, datasourceErr := reader.WatchDatasource()
	if datasourceErr != nil {
		return nil, "", errs.Wrap(datasourceErr, errs.CodeInvalidInput, "The installation has no metrics data source.")
	}
	return reader, datasource, nil
}

// validate checks a definition's title, scope and check before anything is read or written, and returns the check
// as a definition stores it.
func (s *AutoWatchDefinitionService) validate(title string, scope rez.WatchScopeParams, check schematypes.WatchCheckConfig) (schematypes.WatchCheckConfig, error) {
	if title == "" {
		return check, errs.New(errs.CodeInvalidInput, "Give the auto watch definition a title.")
	}
	if scopeErr := watches.ValidateScope(scope); scopeErr != nil {
		return check, scopeErr
	}
	if validateErr := watches.ValidateCheckConfig(check); validateErr != nil {
		return check, validateErr
	}
	return watches.DefinitionCheck(check), nil
}

// sameScope is whether two reads of a definition name the same environment and entity.
func (s *AutoWatchDefinitionService) sameScope(a, b *ent.AutoWatchDefinition) bool {
	return watches.SameScope(a.EnvironmentID, a.KnowledgeEntityID, b.EnvironmentID, b.KnowledgeEntityID)
}

// watchScopeLock resolves and locks the scope of a definition or a standalone watch in the current tenant, in one
// transaction.
type watchScopeLock struct {
	tx *ent.Client
	// watchedEnvironment requires the scope's environment to be watched, as a definition's is. A standalone watch
	// may be scoped to any active environment.
	watchedEnvironment bool
}

// lock resolves the scope, with the entity a merge left in place of the one named. It share-locks the active
// environment, which archiving waits for, and key-share locks the entity, so a merge waits for the definition or
// watch to commit and then re-points it.
func (l watchScopeLock) lock(ctx context.Context, scope rez.WatchScopeParams) (rez.WatchScopeParams, error) {
	var resolved rez.WatchScopeParams
	if scope.EnvironmentID != nil {
		if environmentErr := l.lockEnvironment(ctx, *scope.EnvironmentID); environmentErr != nil {
			return resolved, environmentErr
		}
		resolved.EnvironmentID = scope.EnvironmentID
	}
	if scope.EntityID != nil {
		entityID, resolveErr := ent.ResolveKnowledgeEntityID(ctx, l.tx, *scope.EntityID)
		if resolveErr != nil {
			if ent.IsNotFound(resolveErr) {
				return resolved, errs.New(errs.CodeInvalidInput, "The entity does not exist.")
			}
			return resolved, fmt.Errorf("resolve watch scope entity: %w", resolveErr)
		}
		resolved.EntityID = &entityID
	}
	return resolved, nil
}

// lockEnvironment takes a share lock on the active environment, which archiving the environment waits for.
func (l watchScopeLock) lockEnvironment(ctx context.Context, environmentID uuid.UUID) error {
	lockEnvironment := l.tx.Environment.Query().
		Where(environment.ID(environmentID), environment.ArchivedAtIsNil()).
		ForShare()
	env, lockErr := lockEnvironment.Only(ctx)
	if lockErr != nil {
		if ent.IsNotFound(lockErr) {
			return errs.New(errs.CodeInvalidInput, "The environment does not exist or is archived.")
		}
		return fmt.Errorf("lock environment: %w", lockErr)
	}
	if l.watchedEnvironment && env.WatchMode != environment.WatchModeWatched {
		return errs.New(errs.CodeInvalidInput, "Scope the auto watch definition to a watched environment.")
	}
	return nil
}

func (s *AutoWatchDefinitionService) MatchAutoWatchDefinitions(ctx context.Context, changePointID uuid.UUID) ([]rez.AutoWatchMatch, error) {
	client := s.db.Client(ctx)
	queryDeployment := client.ChangePoint.Query().
		Where(cp.ID(changePointID), cp.Kind(projections.KindDeployment)).
		WithInvolvement(func(query *ent.ChangePointInvolvementQuery) {
			query.Where(cpi.Role(projections.RoleChangedSubject)).
				WithSubjectAlias(func(query *ent.KnowledgeSubjectAliasQuery) {
					query.Select(ksa.FieldEntityID)
				})
		})
	deployment, deploymentErr := queryDeployment.Only(ctx)
	if deploymentErr != nil {
		return nil, fmt.Errorf("get deployment: %w", deploymentErr)
	}
	changed := mapset.NewSet[uuid.UUID]()
	for _, involvement := range deployment.Edges.Involvement {
		if alias := involvement.Edges.SubjectAlias; alias != nil && alias.EntityID != nil {
			changed.Add(*alias.EntityID)
		}
	}
	entityMatches := awd.KnowledgeEntityIDIsNil()
	if !changed.IsEmpty() {
		entityMatches = awd.Or(entityMatches, awd.KnowledgeEntityIDIn(changed.ToSlice()...))
	}

	queryDefinitions := client.AutoWatchDefinition.Query().
		Where(
			awd.DisabledAtIsNil(),
			awd.Or(awd.EnvironmentIDIsNil(), awd.EnvironmentID(deployment.EnvironmentID)),
			entityMatches,
		).
		Order(awd.ByCreatedAt(), awd.ByID())
	definitions, queryErr := queryDefinitions.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query auto watch definitions: %w", queryErr)
	}

	datasources := map[uuid.UUID]installationDatasource{}
	matches := make([]rez.AutoWatchMatch, 0, len(definitions))
	for _, definition := range definitions {
		eligibility, datasource := s.eligibility(ctx, definition, datasources)
		match := rez.AutoWatchMatch{Definition: definition, Eligibility: eligibility}
		if eligibility == rez.WatchReadEligible {
			match.Datasource = datasource
		}
		matches = append(matches, match)
	}
	return matches, nil
}

func (s *AutoWatchDefinitionService) AutoWatchDefinitionReadEligibility(ctx context.Context, definitions []*ent.AutoWatchDefinition) map[uuid.UUID]rez.WatchReadEligibility {
	datasources := map[uuid.UUID]installationDatasource{}
	eligibility := make(map[uuid.UUID]rez.WatchReadEligibility, len(definitions))
	for _, definition := range definitions {
		eligibility[definition.ID], _ = s.eligibility(ctx, definition, datasources)
	}
	return eligibility
}

// eligibility is whether the definition may read now, and the datasource its installation reads.
func (s *AutoWatchDefinitionService) eligibility(ctx context.Context, definition *ent.AutoWatchDefinition, datasources map[uuid.UUID]installationDatasource) (rez.WatchReadEligibility, string) {
	current := s.currentDatasource(ctx, definition.Check.ProviderRead.IntegrationID, datasources)
	eligibility := watches.Eligibility(watches.EligibilityInput{
		VerifiedAt:         definition.VerifiedAt,
		Verification:       definition.Verification,
		IntegrationRemoved: current.removed,
		Datasource:         current.datasource,
	})
	return eligibility, current.datasource
}

// installationDatasource is the datasource an installation reads watch metrics from now: empty when it cannot, and
// removed when the installation no longer exists.
type installationDatasource struct {
	datasource string
	removed    bool
}

// currentDatasource is the datasource the installation reads watch metrics from now, each installation looked
// up once.
func (s *AutoWatchDefinitionService) currentDatasource(ctx context.Context, integrationID uuid.UUID, datasources map[uuid.UUID]installationDatasource) installationDatasource {
	if current, looked := datasources[integrationID]; looked {
		return current
	}
	var current installationDatasource
	reader, lookupErr := integrations.LookupInstallationAs[integrations.WatchMetricReader](ctx, s.integrations, integrationID)
	switch {
	case errors.Is(lookupErr, errs.ErrNotFound):
		current.removed = true
	case lookupErr == nil:
		if datasource, datasourceErr := reader.WatchDatasource(); datasourceErr == nil {
			current.datasource = datasource
		}
	}
	datasources[integrationID] = current
	return current
}
