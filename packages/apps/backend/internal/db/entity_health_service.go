package db

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ehc "github.com/rezible/rezible/ent/entityhealthcheck"
	ehp "github.com/rezible/rezible/ent/entityhealthprofile"
	"github.com/rezible/rezible/ent/environment"
	envsegment "github.com/rezible/rezible/ent/environmentsegment"
	"github.com/rezible/rezible/ent/integration"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/entityhealth"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/jobs"
	"github.com/rezible/rezible/pkg/watches"
)

// entityHealthTenantLockNamespace serializes, within a tenant, the two health decisions that count rows no single row
// represents: saving an enabled profile, which counts the tenant's enabled checks against
// entityhealth.MaxEnabledChecks, and granting a poll's claim, which counts its installation's live claims against
// entityHealthInstallationClaims. Each holds the key through its write and commit.
const entityHealthTenantLockNamespace = "entity_health_tenant"

type EntityHealthService struct {
	db    rez.Database
	clock rez.Clock
	jobs  rez.JobService
	reads requestErrorRatioReads
}

var _ rez.EntityHealthService = (*EntityHealthService)(nil)

func NewEntityHealthService(db rez.Database, clock rez.Clock, js rez.JobService, integrations rez.InstalledIntegrationGetter) *EntityHealthService {
	return &EntityHealthService{db: db, clock: clock, jobs: js, reads: requestErrorRatioReads{integrations: integrations}}
}

func (s *EntityHealthService) PreviewEntityHealthBinding(ctx context.Context, params rez.PreviewEntityHealthBindingParams) (*rez.EntityHealthBindingPreview, error) {
	if _, managerErr := s.manager(ctx); managerErr != nil {
		return nil, managerErr
	}
	if scopeErr := s.validateScope(params.Scope); scopeErr != nil {
		return nil, scopeErr
	}
	if params.IntegrationID == uuid.Nil {
		return nil, errs.New(errs.CodeInvalidInput, "Choose the metrics installation the check reads.")
	}
	if readErr := watches.ValidateErrorRatioRead(params.Read); readErr != nil {
		return nil, readErr
	}
	var segments []uuid.UUID
	if params.SegmentID != nil {
		segments = append(segments, *params.SegmentID)
	}
	scope := entityHealthScope{client: s.db.Client(ctx)}
	if _, scopeErr := scope.check(ctx, params.Scope, segments); scopeErr != nil {
		return nil, scopeErr
	}
	if installationErr := scope.checkInstallations(ctx, []uuid.UUID{params.IntegrationID}); installationErr != nil {
		return nil, installationErr
	}
	verification, verifyErr := s.reads.verify(ctx, params.IntegrationID, params.Read, s.clock.Now())
	if verifyErr != nil {
		return nil, verifyErr
	}
	return &rez.EntityHealthBindingPreview{
		Scope:         params.Scope,
		SegmentID:     params.SegmentID,
		IntegrationID: params.IntegrationID,
		Read:          params.Read,
		Verification:  verification.Result,
		SeriesSample:  verification.SeriesSample,
		ZeroTraffic:   verification.Result.Verified() && verification.Result.ZeroTraffic(),
	}, nil
}

func (s *EntityHealthService) SaveEntityHealthProfile(ctx context.Context, params rez.SaveEntityHealthProfileParams) (*ent.EntityHealthProfile, error) {
	actor, managerErr := s.manager(ctx)
	if managerErr != nil {
		return nil, managerErr
	}
	if scopeErr := s.validateScope(params.Scope); scopeErr != nil {
		return nil, scopeErr
	}
	if params.ExpectedVersion < 0 {
		return nil, errs.New(errs.CodeInvalidInput, "The expected version is zero or more.")
	}
	checks, checksErr := s.prepareChecks(params.Checks)
	if checksErr != nil {
		return nil, checksErr
	}

	// Bindings are verified against their installations before the transaction, so no lock spans a provider call.
	// The cheap rejections run first, so a save they refuse makes no provider call. The transaction checks them
	// again under its locks, plans the save again from the locked rows and refuses it if a binding the plan
	// verifies was not verified here.
	client := s.db.Client(ctx)
	current, currentErr := s.lockedProfile(ctx, client, params.Scope.EntityID, params.Scope.EnvironmentID, false)
	if currentErr != nil {
		return nil, currentErr
	}
	plan, planErr := newEntityHealthSavePlan(current, checks, params)
	if planErr != nil {
		return nil, planErr
	}
	scope := entityHealthScope{client: client}
	env, scopeErr := scope.check(ctx, params.Scope, plan.segments())
	if scopeErr != nil {
		return nil, scopeErr
	}
	if installationErr := scope.checkInstallations(ctx, plan.verifiedInstallations()); installationErr != nil {
		return nil, installationErr
	}
	if eligibleErr := s.checkEnablement(ctx, client, env, current, plan); eligibleErr != nil {
		return nil, eligibleErr
	}
	verified, verifyErr := s.verifyBindings(ctx, plan)
	if verifyErr != nil {
		return nil, verifyErr
	}

	saved, saveErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (uuid.UUID, error) {
		// Locks are taken in the order every health writer uses: the entity and environment, then the installations
		// the checks read, then the tenant's health key, then the profile and its checks in ID order.
		scope := entityHealthScope{client: tx, lock: true}
		env, scopeErr := scope.check(ctx, params.Scope, plan.segments())
		if scopeErr != nil {
			return uuid.Nil, scopeErr
		}
		if params.Enabled && env.WatchMode != environment.WatchModeWatched {
			return uuid.Nil, errs.New(errs.CodeInvalidInput, "Health checks poll only in a watched environment.")
		}
		// Reconfiguring or deleting an installation locks its row before invalidating the checks bound to it, so
		// with the rows locked, no installation moves off the datasource the save accepts until it commits.
		if datasourceErr := s.lockCurrentDatasources(ctx, tx, plan); datasourceErr != nil {
			return uuid.Nil, datasourceErr
		}
		if params.Enabled {
			if lockErr := s.db.AcquireTxLocks(ctx, entityHealthTenantLockNamespace, "tenant"); lockErr != nil {
				return uuid.Nil, fmt.Errorf("lock enabled health checks: %w", lockErr)
			}
		}
		locked, lockErr := s.lockedProfile(ctx, tx, params.Scope.EntityID, params.Scope.EnvironmentID, true)
		if lockErr != nil {
			return uuid.Nil, lockErr
		}
		lockedPlan, planErr := newEntityHealthSavePlan(locked, checks, params)
		if planErr != nil {
			return uuid.Nil, planErr
		}
		for i, check := range lockedPlan.checks {
			if check.verify && verified[i] == nil {
				return uuid.Nil, errs.New(errs.CodeConflict, "The health profile changed meanwhile. Reload it and try again.")
			}
		}
		if params.Enabled {
			if limitErr := s.checkEnabledLimit(ctx, tx, locked, len(checks)); limitErr != nil {
				return uuid.Nil, limitErr
			}
		}
		if !lockedPlan.effective() {
			return locked.ID, nil
		}
		write := entityHealthProfileWrite{
			tx:             tx,
			scheduleWakeUp: s.scheduleWakeUp,
			plan:           lockedPlan,
			verified:       verified,
			actor:          actor,
			entityID:       params.Scope.EntityID,
			environmentID:  params.Scope.EnvironmentID,
			now:            s.clock.Now(),
		}
		return write.apply(ctx)
	})
	if saveErr != nil {
		if _, isConstraint := s.db.IsConstraintError(saveErr); isConstraint {
			return nil, errs.Wrap(saveErr, errs.CodeConflict, "The health profile changed meanwhile. Reload it and try again.")
		}
		return nil, saveErr
	}
	return s.db.Client(ctx).EntityHealthProfile.Query().
		Where(ehp.ID(saved)).
		WithChecks(s.currentChecks).
		Only(ctx)
}

// manager is the user making a configuration change, who must manage the organization.
func (s *EntityHealthService) manager(ctx context.Context) (uuid.UUID, error) {
	execCtx := execution.GetContext(ctx)
	if !execCtx.HasScope(execution.ScopeOrganizationManage) {
		return uuid.Nil, errs.New(errs.CodeForbidden, "Only an admin can configure entity health.")
	}
	userID, isUser := execCtx.UserID()
	if !isUser {
		return uuid.Nil, errs.New(errs.CodeForbidden, "Only a person can configure entity health.")
	}
	return userID, nil
}

func (s *EntityHealthService) validateScope(scope rez.EntityHealthScopeParams) error {
	if scope.EntityID == uuid.Nil {
		return errs.New(errs.CodeInvalidInput, "Choose the entity.")
	}
	if scope.EnvironmentID == uuid.Nil {
		return errs.New(errs.CodeInvalidInput, "Choose the environment.")
	}
	return nil
}

// prepareChecks trims the checks' text, applies the default minimum request count and validates each check, then
// refuses a profile without checks, a check named twice and two checks with the same binding.
func (s *EntityHealthService) prepareChecks(params []rez.SaveEntityHealthCheckParams) ([]rez.SaveEntityHealthCheckParams, error) {
	if len(params) == 0 {
		return nil, errs.New(errs.CodeInvalidInput, "A health profile needs at least one check.")
	}
	checks := make([]rez.SaveEntityHealthCheckParams, 0, len(params))
	ids := mapset.NewSet[uuid.UUID]()
	for _, check := range params {
		check.Name = strings.TrimSpace(check.Name)
		check.Responsibility = strings.TrimSpace(check.Responsibility)
		if check.Name == "" {
			return nil, errs.New(errs.CodeInvalidInput, "Give each health check a name.")
		}
		if check.ID != nil && !ids.Add(*check.ID) {
			return nil, errs.New(errs.CodeInvalidInput, "A health check appears twice.")
		}
		if objective := check.Config.RequestErrorRatio; objective != nil && objective.MinRequests == 0 {
			withDefault := *objective
			withDefault.MinRequests = entityhealth.DefaultMinRequests
			check.Config.RequestErrorRatio = &withDefault
		}
		if configErr := entityhealth.ValidateConfig(check.Config); configErr != nil {
			return nil, configErr
		}
		binding := entityhealth.ConfigBinding(check.Config, check.SegmentID)
		for _, earlier := range checks {
			if entityhealth.ConfigBinding(earlier.Config, earlier.SegmentID).Same(binding) {
				return nil, errs.New(errs.CodeInvalidInput, fmt.Sprintf(
					"The checks %q and %q read the same series. Each check needs its own read.", earlier.Name, check.Name))
			}
		}
		checks = append(checks, check)
	}
	return checks, nil
}

// verifyBindings verifies every binding the plan needs verified against its installation's current datasource, by
// check index, and checks locally that every binding it keeps for an enabled profile still reads the datasource
// it was verified against.
func (s *EntityHealthService) verifyBindings(ctx context.Context, plan *entityHealthSavePlan) (map[int]*schematypes.WatchVerification, error) {
	verified := make(map[int]*schematypes.WatchVerification)
	now := s.clock.Now()
	for i, check := range plan.checks {
		objective := check.params.Config.RequestErrorRatio
		if !check.verify {
			if plan.enabled {
				if currentErr := s.checkCurrentDatasource(ctx, check); currentErr != nil {
					return nil, currentErr
				}
			}
			continue
		}
		readVerification, verifyErr := s.reads.verify(ctx, objective.IntegrationID, objective.Read, now)
		if verifyErr != nil {
			return nil, verifyErr
		}
		verification := &readVerification.Result
		if !verification.Verified() {
			return nil, errs.New(errs.CodeInvalidInput, fmt.Sprintf(
				"The read of check %q did not verify against its installation. Preview it to see why.", check.params.Name))
		}
		if verification.Datasource != objective.Datasource {
			return nil, errs.New(errs.CodeConflict, fmt.Sprintf(
				"The installation of check %q now reads another data source. Preview it and confirm its scope again.", check.params.Name))
		}
		verified[i] = verification
	}
	return verified, nil
}

// checkCurrentDatasource refuses a binding whose installation no longer reads the datasource it was verified
// against, or cannot read at all. It makes no provider call.
func (s *EntityHealthService) checkCurrentDatasource(ctx context.Context, check entityHealthPlannedCheck) error {
	objective := check.params.Config.RequestErrorRatio
	drifted := errs.New(errs.CodeConflict, fmt.Sprintf(
		"The installation of check %q now reads another data source. Preview it and confirm its scope again.", check.params.Name))
	reader, readerErr := s.reads.reader(ctx, objective.IntegrationID)
	if readerErr != nil {
		return errs.Wrap(readerErr, drifted.Code, drifted.Public)
	}
	if datasource, datasourceErr := reader.WatchDatasource(); datasourceErr != nil || datasource != objective.Datasource {
		return drifted
	}
	return nil
}

// lockCurrentDatasources locks, in ID order, the installations of the bindings the save leaves valid: those it
// verifies, and those an enabled profile keeps. Each must still read the datasource the binding was verified against.
func (s *EntityHealthService) lockCurrentDatasources(ctx context.Context, tx *ent.Client, plan *entityHealthSavePlan) error {
	bound := plan.bound()
	if len(bound) == 0 {
		return nil
	}
	integrationIDs := mapset.NewSet[uuid.UUID]()
	for _, check := range bound {
		integrationIDs.Add(check.params.Config.RequestErrorRatio.IntegrationID)
	}
	lockInstallations := tx.Integration.Query().
		Where(integration.IDIn(integrationIDs.ToSlice()...)).
		Order(integration.ByID()).
		ForUpdate()
	locked, lockErr := lockInstallations.IDs(ctx)
	if lockErr != nil {
		return fmt.Errorf("lock health check installations: %w", lockErr)
	}
	if len(locked) != integrationIDs.Cardinality() {
		return errs.New(errs.CodeConflict, "An installation a check reads was removed. Preview the check again.")
	}
	for _, check := range bound {
		if currentErr := s.checkCurrentDatasource(ctx, check); currentErr != nil {
			return currentErr
		}
	}
	return nil
}

// checkEnablement refuses, before any provider call, to enable a profile outside a watched environment or beyond
// the organization's enabled checks. The transaction checks both again under its locks.
func (s *EntityHealthService) checkEnablement(ctx context.Context, client *ent.Client, env *ent.Environment, current *ent.EntityHealthProfile, plan *entityHealthSavePlan) error {
	if !plan.enabled {
		return nil
	}
	if env.WatchMode != environment.WatchModeWatched {
		return errs.New(errs.CodeInvalidInput, "Health checks poll only in a watched environment.")
	}
	return s.checkEnabledLimit(ctx, client, current, len(plan.checks))
}

// checkEnabledLimit refuses an enabled profile that would take the organization's enabled checks over the limit,
// counting the profile's own checks as replaced. Only a caller holding the tenant's health key can rely on
// the count staying true until it commits.
func (s *EntityHealthService) checkEnabledLimit(ctx context.Context, client *ent.Client, current *ent.EntityHealthProfile, proposed int) error {
	enabled, countErr := s.countOtherEnabledChecks(ctx, client, current)
	if countErr != nil {
		return countErr
	}
	if enabled+proposed > entityhealth.MaxEnabledChecks {
		return errs.New(errs.CodeConflict, fmt.Sprintf(
			"An organization can poll at most %d health checks. Disable another profile's checks first.", entityhealth.MaxEnabledChecks))
	}
	return nil
}

// countOtherEnabledChecks counts the current checks of the organization's enabled profiles other than current.
func (s *EntityHealthService) countOtherEnabledChecks(ctx context.Context, client *ent.Client, current *ent.EntityHealthProfile) (int, error) {
	otherProfiles := []predicate.EntityHealthProfile{ehp.Enabled(true)}
	if current != nil {
		otherProfiles = append(otherProfiles, ehp.IDNEQ(current.ID))
	}
	countEnabled := client.EntityHealthCheck.Query().
		Where(ehc.RemovedAtIsNil(), ehc.HasProfileWith(otherProfiles...))
	enabled, countErr := countEnabled.Count(ctx)
	if countErr != nil {
		return 0, fmt.Errorf("count enabled health checks: %w", countErr)
	}
	return enabled, nil
}

func (s *EntityHealthService) queryProfile(client *ent.Client, entityID, environmentID uuid.UUID) *ent.EntityHealthProfileQuery {
	return client.EntityHealthProfile.Query().
		Where(ehp.KnowledgeEntityID(entityID), ehp.EnvironmentID(environmentID), ehp.RetiredAtIsNil())
}

func (s *EntityHealthService) currentChecks(query *ent.EntityHealthCheckQuery) {
	query.Where(ehc.RemovedAtIsNil()).
		Order(ehc.ByCreatedAt(), ehc.ByID())
}

// lockedProfile returns the entity's profile in the environment with its current checks, nil when it has none.
// With lock, it locks the profile and then its checks FOR UPDATE, in ID order.
func (s *EntityHealthService) lockedProfile(ctx context.Context, client *ent.Client, entityID, environmentID uuid.UUID, lock bool) (*ent.EntityHealthProfile, error) {
	queryProfile := s.queryProfile(client, entityID, environmentID)
	if lock {
		queryProfile.ForUpdate()
	}
	profile, profileErr := queryProfile.Only(ctx)
	if profileErr != nil {
		if ent.IsNotFound(profileErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("get entity health profile: %w", profileErr)
	}
	queryChecks := client.EntityHealthCheck.Query().
		Where(ehc.ProfileID(profile.ID), ehc.RemovedAtIsNil()).
		Order(ehc.ByID())
	if lock {
		queryChecks.ForUpdate()
	}
	checks, checksErr := queryChecks.All(ctx)
	if checksErr != nil {
		return nil, fmt.Errorf("get entity health checks: %w", checksErr)
	}
	profile.Edges.Checks = checks
	return profile, nil
}

// entityHealthScope checks a profile's entity, environment and check segments in the current tenant. With lock,
// it key-share locks the entity, which a merge waits for, and share-locks the environment, which archiving it,
// changing its watch mode and archiving one of its segments wait for.
type entityHealthScope struct {
	client *ent.Client
	lock   bool
}

// check returns the active environment once the entity is found as named, not merged away, and every segment is an
// active segment of the environment.
func (c entityHealthScope) check(ctx context.Context, scope rez.EntityHealthScopeParams, segmentIDs []uuid.UUID) (*ent.Environment, error) {
	resolve := ent.CanonicalKnowledgeEntityID
	if c.lock {
		resolve = ent.ResolveKnowledgeEntityID
	}
	entityID, resolveErr := resolve(ctx, c.client, scope.EntityID)
	if resolveErr != nil {
		if ent.IsNotFound(resolveErr) {
			return nil, errs.New(errs.CodeNotFound, "The entity does not exist.")
		}
		return nil, fmt.Errorf("resolve entity: %w", resolveErr)
	}
	if entityID != scope.EntityID {
		return nil, errs.New(errs.CodeConflict, "The entity was merged into another. Configure the entity it was merged into.")
	}
	if !c.lock {
		// Resolving without a lock returns a missing entity as it is.
		exists, existsErr := c.client.KnowledgeEntity.Query().
			Where(kne.ID(entityID)).
			Exist(ctx)
		if existsErr != nil {
			return nil, fmt.Errorf("query entity: %w", existsErr)
		}
		if !exists {
			return nil, errs.New(errs.CodeNotFound, "The entity does not exist.")
		}
	}

	queryEnvironment := c.client.Environment.Query().
		Where(environment.ID(scope.EnvironmentID))
	if c.lock {
		queryEnvironment.ForShare()
	}
	env, envErr := queryEnvironment.Only(ctx)
	if envErr != nil {
		if ent.IsNotFound(envErr) {
			return nil, errs.New(errs.CodeNotFound, "The environment does not exist.")
		}
		return nil, fmt.Errorf("get environment: %w", envErr)
	}
	if env.ArchivedAt != nil {
		return nil, errs.New(errs.CodeInvalidInput, "The environment is archived.")
	}

	distinct := mapset.NewSet(segmentIDs...)
	if distinct.IsEmpty() {
		return env, nil
	}
	countSegments := c.client.EnvironmentSegment.Query().
		Where(
			envsegment.IDIn(distinct.ToSlice()...),
			envsegment.EnvironmentID(env.ID),
			envsegment.ArchivedAtIsNil(),
		)
	found, countErr := countSegments.Count(ctx)
	if countErr != nil {
		return nil, fmt.Errorf("count segments: %w", countErr)
	}
	if found != distinct.Cardinality() {
		return nil, errs.New(errs.CodeInvalidInput, "A check's segment is not an active segment of the environment.")
	}
	return env, nil
}

// checkInstallations refuses an installation that does not exist in the current tenant.
func (c entityHealthScope) checkInstallations(ctx context.Context, integrationIDs []uuid.UUID) error {
	distinct := mapset.NewSet(integrationIDs...)
	if distinct.IsEmpty() {
		return nil
	}
	found, countErr := c.client.Integration.Query().
		Where(integration.IDIn(distinct.ToSlice()...)).
		Count(ctx)
	if countErr != nil {
		return fmt.Errorf("count installations: %w", countErr)
	}
	if found != distinct.Cardinality() {
		return errs.New(errs.CodeNotFound, "The metrics installation does not exist.")
	}
	return nil
}

// entityHealthSavePlan is a save's checks matched against the profile's current checks.
type entityHealthSavePlan struct {
	current *ent.EntityHealthProfile
	enabled bool
	checks  []entityHealthPlannedCheck
}

// entityHealthPlannedCheck is one check of a save, with the current check it keeps and whether its binding must be
// verified and confirmed.
type entityHealthPlannedCheck struct {
	params   rez.SaveEntityHealthCheckParams
	existing *ent.EntityHealthCheck
	// verify is a new or changed binding, or an invalid binding being enabled.
	verify bool
}

// newEntityHealthSavePlan matches the checks with the current profile's at the expected version. A binding to verify
// needs the manager's confirmation of its scope.
func newEntityHealthSavePlan(current *ent.EntityHealthProfile, checks []rez.SaveEntityHealthCheckParams, params rez.SaveEntityHealthProfileParams) (*entityHealthSavePlan, error) {
	version := 0
	if current != nil {
		version = current.Version
	}
	if params.ExpectedVersion != version {
		return nil, errs.New(errs.CodeConflict, "The health profile changed since it was loaded. Reload it and try again.")
	}
	existing := make(map[uuid.UUID]*ent.EntityHealthCheck)
	if current != nil {
		for _, check := range current.Edges.Checks {
			existing[check.ID] = check
		}
	}
	plan := &entityHealthSavePlan{current: current, enabled: params.Enabled}
	for _, check := range checks {
		planned := entityHealthPlannedCheck{params: check}
		if check.ID != nil {
			kept, isKept := existing[*check.ID]
			if !isKept {
				return nil, errs.New(errs.CodeInvalidInput, fmt.Sprintf("Check %q is not part of the profile. Reload it and try again.", check.Name))
			}
			planned.existing = kept
		}
		sameBinding := planned.existing != nil &&
			entityhealth.ConfigBinding(planned.existing.Config, planned.existing.EnvironmentSegmentID).
				Same(entityhealth.ConfigBinding(check.Config, check.SegmentID))
		// An invalid binding kept as it is is verified when the profile is enabled or the manager confirms it again;
		// a profile can be disabled without revalidating it.
		planned.verify = !sameBinding || (!planned.bindingValid() && (params.Enabled || check.ScopeConfirmed))
		if planned.verify && !check.ScopeConfirmed {
			return nil, errs.New(errs.CodeInvalidInput, fmt.Sprintf(
				"Preview the read of check %q and confirm the entity, environment and segment it isolates.", check.Name))
		}
		plan.checks = append(plan.checks, planned)
	}
	return plan, nil
}

// bindingValid is a kept check whose binding is not known to be invalid.
func (c entityHealthPlannedCheck) bindingValid() bool {
	return c.existing != nil && c.existing.IntegrationID != nil && c.existing.InvalidatedAt == nil
}

// verifiedInstallations are the installations of the bindings the save verifies.
func (p *entityHealthSavePlan) verifiedInstallations() []uuid.UUID {
	var integrationIDs []uuid.UUID
	for _, check := range p.checks {
		if check.verify {
			integrationIDs = append(integrationIDs, check.params.Config.RequestErrorRatio.IntegrationID)
		}
	}
	return integrationIDs
}

// bound are the checks whose bindings the save leaves valid: those it verifies, and those an enabled profile keeps.
func (p *entityHealthSavePlan) bound() []entityHealthPlannedCheck {
	var bound []entityHealthPlannedCheck
	for _, check := range p.checks {
		if check.verify || p.enabled {
			bound = append(bound, check)
		}
	}
	return bound
}

// segments are the segments the bindings the save verifies are confined to. A kept binding keeps its segment, which
// an archive has already invalidated if it no longer exists.
func (p *entityHealthSavePlan) segments() []uuid.UUID {
	var segments []uuid.UUID
	for _, check := range p.checks {
		if check.verify && check.params.SegmentID != nil {
			segments = append(segments, *check.params.SegmentID)
		}
	}
	return segments
}

// effective reports whether the save changes the profile: its creation, enablement, the set of checks, or any
// check's text, scope, rule or binding.
func (p *entityHealthSavePlan) effective() bool {
	if p.current == nil || p.current.Enabled != p.enabled || len(p.current.Edges.Checks) != len(p.checks) {
		return true
	}
	return slices.ContainsFunc(p.checks, func(check entityHealthPlannedCheck) bool {
		return check.changed()
	})
}

// changed reports whether the save changes the check it keeps, or adds it.
func (c entityHealthPlannedCheck) changed() bool {
	if c.existing == nil || c.verify {
		return true
	}
	if c.existing.Name != c.params.Name || c.existing.Responsibility != c.params.Responsibility {
		return true
	}
	stored, saved := c.existing.Config.RequestErrorRatio, c.params.Config.RequestErrorRatio
	return c.existing.Config.Kind != c.params.Config.Kind ||
		stored == nil || saved == nil ||
		stored.MaxErrorRatio != saved.MaxErrorRatio ||
		stored.MinRequests != saved.MinRequests
}

// entityHealthProfileWrite applies an effective save under the plan's locks: a new version, whose schedule is
// anchored now when enabled, with every check's claim revoked and, when enabled, its first poll scheduled in the
// save's transaction.
type entityHealthProfileWrite struct {
	tx             *ent.Client
	scheduleWakeUp func(context.Context, jobs.RunEntityHealthCheck) (int64, error)
	plan           *entityHealthSavePlan
	verified       map[int]*schematypes.WatchVerification
	actor          uuid.UUID
	entityID       uuid.UUID
	environmentID  uuid.UUID
	now            time.Time
}

func (w entityHealthProfileWrite) apply(ctx context.Context) (uuid.UUID, error) {
	profileID, version, profileErr := w.saveProfile(ctx)
	if profileErr != nil {
		return uuid.Nil, profileErr
	}
	var nextDue *time.Time
	if w.plan.enabled {
		due := entityhealth.Schedule{Anchor: w.now}.NextDue(w.now)
		nextDue = &due
	}

	saved := make([]uuid.UUID, 0, len(w.plan.checks))
	for i, check := range w.plan.checks {
		checkID, saveErr := w.saveCheck(ctx, profileID, check, w.verified[i], nextDue)
		if saveErr != nil {
			return uuid.Nil, saveErr
		}
		saved = append(saved, checkID)
		if nextDue != nil {
			wakeUp := jobs.RunEntityHealthCheck{ProfileID: profileID, Version: version, CheckID: checkID, WakeAt: *nextDue}
			if _, scheduleErr := w.scheduleWakeUp(ctx, wakeUp); scheduleErr != nil {
				return uuid.Nil, scheduleErr
			}
		}
	}
	removeChecks := w.tx.EntityHealthCheck.Update().
		Where(ehc.ProfileID(profileID), ehc.RemovedAtIsNil(), ehc.IDNotIn(saved...)).
		SetRemovedAt(w.now).
		ClearNextDueAt().
		ClearClaimToken().
		ClearClaimExpiresAt()
	if removeErr := removeChecks.Exec(ctx); removeErr != nil {
		return uuid.Nil, fmt.Errorf("remove health checks: %w", removeErr)
	}
	return profileID, nil
}

// saveProfile creates or updates the profile, returning its ID and new version.
func (w entityHealthProfileWrite) saveProfile(ctx context.Context) (uuid.UUID, int, error) {
	var activatedAt *time.Time
	if w.plan.enabled {
		activatedAt = &w.now
	}
	if current := w.plan.current; current != nil {
		updateProfile := w.tx.EntityHealthProfile.UpdateOne(current).
			AddVersion(1).
			SetEnabled(w.plan.enabled).
			SetNillableActivatedAt(activatedAt)
		if activatedAt == nil {
			updateProfile.ClearActivatedAt()
		}
		if updateErr := updateProfile.Exec(ctx); updateErr != nil {
			return uuid.Nil, 0, fmt.Errorf("update health profile: %w", updateErr)
		}
		return current.ID, current.Version + 1, nil
	}
	createProfile := w.tx.EntityHealthProfile.Create().
		SetKnowledgeEntityID(w.entityID).
		SetEnvironmentID(w.environmentID).
		SetVersion(1).
		SetEnabled(w.plan.enabled).
		SetNillableActivatedAt(activatedAt)
	created, createErr := createProfile.Save(ctx)
	if createErr != nil {
		return uuid.Nil, 0, fmt.Errorf("create health profile: %w", createErr)
	}
	return created.ID, created.Version, nil
}

// saveCheck creates or updates one check. A verified binding gets a fresh attribution and clears any invalidation;
// a kept binding keeps its attribution and invalidation.
func (w entityHealthProfileWrite) saveCheck(ctx context.Context, profileID uuid.UUID, check entityHealthPlannedCheck, verification *schematypes.WatchVerification, nextDue *time.Time) (uuid.UUID, error) {
	params := check.params
	if check.existing == nil {
		createCheck := w.tx.EntityHealthCheck.Create().
			SetProfileID(profileID).
			SetName(params.Name).
			SetResponsibility(params.Responsibility).
			SetNillableEnvironmentSegmentID(params.SegmentID).
			SetKind(params.Config.Kind).
			SetConfig(params.Config).
			SetIntegrationID(params.Config.RequestErrorRatio.IntegrationID).
			SetAttribution(w.attribution(params, verification)).
			SetNillableNextDueAt(nextDue)
		created, createErr := createCheck.Save(ctx)
		if createErr != nil {
			return uuid.Nil, fmt.Errorf("create health check: %w", createErr)
		}
		return created.ID, nil
	}

	updateCheck := w.tx.EntityHealthCheck.UpdateOne(check.existing).
		SetName(params.Name).
		SetResponsibility(params.Responsibility).
		SetKind(params.Config.Kind).
		SetConfig(params.Config).
		ClearClaimToken().
		ClearClaimExpiresAt()
	if params.SegmentID != nil {
		updateCheck.SetEnvironmentSegmentID(*params.SegmentID)
	} else {
		updateCheck.ClearEnvironmentSegmentID()
	}
	if check.verify {
		updateCheck.SetIntegrationID(params.Config.RequestErrorRatio.IntegrationID).
			SetAttribution(w.attribution(params, verification)).
			ClearInvalidatedAt().
			ClearInvalidation()
	}
	if nextDue != nil {
		updateCheck.SetNextDueAt(*nextDue)
	} else {
		updateCheck.ClearNextDueAt()
	}
	if updateErr := updateCheck.Exec(ctx); updateErr != nil {
		return uuid.Nil, fmt.Errorf("update health check: %w", updateErr)
	}
	return check.existing.ID, nil
}

// attribution records the manager's confirmation of the subject a verified binding isolates.
func (w entityHealthProfileWrite) attribution(params rez.SaveEntityHealthCheckParams, verification *schematypes.WatchVerification) schematypes.EntityHealthAttribution {
	return schematypes.EntityHealthAttribution{
		ConfirmedBy:   w.actor,
		ConfirmedAt:   w.now,
		EntityID:      w.entityID,
		EnvironmentID: w.environmentID,
		SegmentID:     params.SegmentID,
		Verification:  *verification,
	}
}
