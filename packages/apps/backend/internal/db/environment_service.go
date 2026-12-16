package db

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	awd "github.com/rezible/rezible/ent/autowatchdefinition"
	ehc "github.com/rezible/rezible/ent/entityhealthcheck"
	ehp "github.com/rezible/rezible/ent/entityhealthprofile"
	"github.com/rezible/rezible/ent/environment"
	envalias "github.com/rezible/rezible/ent/environmentalias"
	envsegment "github.com/rezible/rezible/ent/environmentsegment"
	"github.com/rezible/rezible/ent/integration"
	intgactivity "github.com/rezible/rezible/ent/integrationactivity"
	"github.com/rezible/rezible/ent/schema/schematypes"
	unresolvedalias "github.com/rezible/rezible/ent/unresolvedenvironmentalias"
	"github.com/rezible/rezible/pkg/environments"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
)

// productionAlias is the alias of the environment every organization is created with.
const productionAlias = "production"

type EnvironmentService struct {
	db           rez.Database
	clock        rez.Clock
	integrations rez.InstalledIntegrationGetter
}

func NewEnvironmentService(db rez.Database, clock rez.Clock, integrations rez.InstalledIntegrationGetter) *EnvironmentService {
	return &EnvironmentService{db: db, clock: clock, integrations: integrations}
}

// EnvironmentOrganizationSeeder seeds the default watched production environment for a newly created
// organization inside the creating transaction. Kept separate from EnvironmentService so OrganizationService
// does not pull in IntegrationService.
type EnvironmentOrganizationSeeder struct {
	db rez.Database
}

var _ OrganizationSeeder = (*EnvironmentOrganizationSeeder)(nil)

func NewEnvironmentOrganizationSeeder(db rez.Database) *EnvironmentOrganizationSeeder {
	return &EnvironmentOrganizationSeeder{db: db}
}

// SeedOrganization creates the watched production environment every organization starts with inside the
// organization's creating transaction, unless the organization already has an environment, archived or not.
func (s *EnvironmentOrganizationSeeder) SeedOrganization(ctx context.Context, _ *ent.Organization) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		exists, existsErr := tx.Environment.Query().Exist(ctx)
		if existsErr != nil {
			return fmt.Errorf("query environments: %w", existsErr)
		}
		if exists {
			return nil
		}
		createEnvironment := tx.Environment.Create().
			SetDisplayName("Production").
			SetIsProduction(true).
			SetWatchMode(environment.WatchModeWatched)
		created, createErr := createEnvironment.Save(ctx)
		if createErr != nil {
			return fmt.Errorf("create production environment: %w", createErr)
		}
		createAlias := tx.EnvironmentAlias.Create().
			SetEnvironmentID(created.ID).
			SetValue(productionAlias)
		if aliasErr := createAlias.Exec(ctx); aliasErr != nil {
			return fmt.Errorf("create production alias: %w", aliasErr)
		}
		return nil
	})
}

func (s *EnvironmentService) ListEnvironments(ctx context.Context) ([]*ent.Environment, error) {
	query := s.db.Client(ctx).Environment.Query().
		Where(environment.ArchivedAtIsNil()).
		Order(environment.ByCreatedAt(), environment.ByID())
	return s.withAliasesAndSegments(query).All(ctx)
}

// withAliasesAndSegments loads an environment query's own aliases and its active segments with theirs.
func (s *EnvironmentService) withAliasesAndSegments(query *ent.EnvironmentQuery) *ent.EnvironmentQuery {
	return query.
		WithAliases(func(q *ent.EnvironmentAliasQuery) {
			q.Where(envalias.EnvironmentSegmentIDIsNil()).
				Order(envalias.ByValue())
		}).
		WithSegments(func(q *ent.EnvironmentSegmentQuery) {
			q.Where(envsegment.ArchivedAtIsNil()).
				Order(envsegment.ByCreatedAt(), envsegment.ByID()).
				WithAliases(func(q *ent.EnvironmentAliasQuery) {
					q.Order(envalias.ByValue())
				})
		})
}

func (s *EnvironmentService) CreateEnvironment(ctx context.Context, params rez.CreateEnvironmentParams) (*ent.Environment, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Environment, error) {
		return s.create(ctx, tx, params)
	})
}

func (s *EnvironmentService) create(ctx context.Context, tx *ent.Client, params rez.CreateEnvironmentParams) (*ent.Environment, error) {
	displayName := strings.TrimSpace(params.DisplayName)
	if displayName == "" {
		return nil, errs.New(errs.CodeInvalidInput, "An environment needs a display name.")
	}
	aliases, aliasesErr := s.normalizeAliases(params.Aliases)
	if aliasesErr != nil {
		return nil, aliasesErr
	}

	createEnvironment := tx.Environment.Create().
		SetDisplayName(displayName).
		SetIsProduction(params.IsProduction).
		SetWatchMode(params.WatchMode)
	created, createErr := createEnvironment.Save(ctx)
	if createErr != nil {
		if ent.IsValidationError(createErr) {
			return nil, errs.New(errs.CodeInvalidInput, "The watch mode is not valid.")
		}
		return nil, fmt.Errorf("create environment: %w", createErr)
	}
	for _, value := range aliases {
		if addErr := s.addAlias(ctx, tx, created.ID, nil, value); addErr != nil {
			return nil, addErr
		}
	}
	return s.get(ctx, tx, created.ID)
}

func (s *EnvironmentService) UpdateEnvironment(ctx context.Context, id uuid.UUID, params rez.UpdateEnvironmentParams) (*ent.Environment, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Environment, error) {
		update := tx.Environment.UpdateOneID(id).
			Where(environment.ArchivedAtIsNil())
		if params.DisplayName != nil {
			displayName := strings.TrimSpace(*params.DisplayName)
			if displayName == "" {
				return nil, errs.New(errs.CodeInvalidInput, "An environment needs a display name.")
			}
			update.SetDisplayName(displayName)
		}
		if params.IsProduction != nil {
			update.SetIsProduction(*params.IsProduction)
		}
		if params.WatchMode != nil {
			update.SetWatchMode(*params.WatchMode)
		}
		if saveErr := update.Exec(ctx); saveErr != nil {
			if ent.IsValidationError(saveErr) {
				return nil, errs.New(errs.CodeInvalidInput, "The watch mode is not valid.")
			}
			return nil, fmt.Errorf("update environment: %w", saveErr)
		}
		// Saving an enabled health profile share-locks its environment, which the update above locked, so no
		// profile is enabled in a passive environment. Returning to watched enables nothing.
		if params.WatchMode != nil && *params.WatchMode != environment.WatchModeWatched {
			health := entityHealthLifecycle{tx: tx, at: s.clock.Now()}
			if disableErr := health.disable(ctx, ehp.EnvironmentID(id)); disableErr != nil {
				return nil, fmt.Errorf("disable environment health profiles: %w", disableErr)
			}
		}
		return s.get(ctx, tx, id)
	})
}

// ArchiveEnvironment archives the environment and its segments unless an installation defaults to it,
// deleting their aliases so the values can name others.
func (s *EnvironmentService) ArchiveEnvironment(ctx context.Context, id uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// Setting a default, adding an alias, creating a segment or recording unresolved segment values takes
		// a share lock on the environment, so this lock keeps any of them from racing with the archive.
		lockEnvironment := tx.Environment.Query().
			Where(environment.ID(id), environment.ArchivedAtIsNil()).
			ForUpdate()
		if _, lockErr := lockEnvironment.Only(ctx); lockErr != nil {
			return fmt.Errorf("lock environment: %w", lockErr)
		}

		queryDefaults := tx.Integration.Query().
			Where(integration.DefaultEnvironmentID(id))
		defaults, defaultsErr := queryDefaults.Exist(ctx)
		if defaultsErr != nil {
			return fmt.Errorf("query integration defaults: %w", defaultsErr)
		}
		if defaults {
			return errs.New(errs.CodeConflict, "An integration defaults to this environment. Change its default environment first.")
		}

		// A segment alias carries its segment's environment, so this deletes the segments' aliases too.
		deleteAliases := tx.EnvironmentAlias.Delete().
			Where(envalias.EnvironmentID(id))
		if _, deleteErr := deleteAliases.Exec(ctx); deleteErr != nil {
			return fmt.Errorf("delete environment aliases: %w", deleteErr)
		}
		// Segment values reported in the environment can no longer be fixed.
		deleteUnresolved := tx.UnresolvedEnvironmentAlias.Delete().
			Where(unresolvedalias.EnvironmentID(id))
		if _, deleteErr := deleteUnresolved.Exec(ctx); deleteErr != nil {
			return fmt.Errorf("delete unresolved segment values: %w", deleteErr)
		}
		now := s.clock.Now()
		archiveSegments := tx.EnvironmentSegment.Update().
			Where(envsegment.EnvironmentID(id), envsegment.ArchivedAtIsNil()).
			SetArchivedAt(now)
		if archiveErr := archiveSegments.Exec(ctx); archiveErr != nil {
			return fmt.Errorf("archive environment segments: %w", archiveErr)
		}
		if archiveErr := tx.Environment.UpdateOneID(id).SetArchivedAt(now).Exec(ctx); archiveErr != nil {
			return fmt.Errorf("archive environment: %w", archiveErr)
		}
		// Creating or enabling a definition share-locks its scope's environment, so none becomes active on it
		// meanwhile.
		if disableErr := (watchDisabling{tx: tx, at: now}).disable(ctx, awd.EnvironmentID(id)); disableErr != nil {
			return fmt.Errorf("disable environment watches: %w", disableErr)
		}
		// Saving a health profile share-locks its environment, so none is enabled on it meanwhile.
		if disableErr := (entityHealthLifecycle{tx: tx, at: now}).disable(ctx, ehp.EnvironmentID(id)); disableErr != nil {
			return fmt.Errorf("disable environment health profiles: %w", disableErr)
		}
		return nil
	})
}

func (s *EnvironmentService) AddEnvironmentAlias(ctx context.Context, environmentID uuid.UUID, value string) (*ent.Environment, error) {
	alias, aliasErr := s.normalizeAlias(value)
	if aliasErr != nil {
		return nil, aliasErr
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.Environment, error) {
		if lockErr := s.lockActiveEnvironment(ctx, tx, environmentID); lockErr != nil {
			return nil, lockErr
		}
		if addErr := s.addAlias(ctx, tx, environmentID, nil, alias); addErr != nil {
			return nil, addErr
		}
		return s.get(ctx, tx, environmentID)
	})
}

func (s *EnvironmentService) RemoveEnvironmentAlias(ctx context.Context, aliasID uuid.UUID) error {
	return s.db.Client(ctx).EnvironmentAlias.DeleteOneID(aliasID).Exec(ctx)
}

// addAlias adds an alias of the environment, or of its segment when one is given. An environment alias then
// deletes the unresolved values it now resolves.
func (s *EnvironmentService) addAlias(ctx context.Context, tx *ent.Client, environmentID uuid.UUID, segmentID *uuid.UUID, value string) error {
	createAlias := tx.EnvironmentAlias.Create().
		SetEnvironmentID(environmentID).
		SetNillableEnvironmentSegmentID(segmentID).
		SetValue(value)
	if createErr := createAlias.Exec(ctx); createErr != nil {
		if _, isConstraint := s.db.IsConstraintError(createErr); isConstraint {
			if segmentID != nil {
				return errs.New(errs.CodeConflict, fmt.Sprintf("The alias %q already names a segment of this environment.", value))
			}
			return errs.New(errs.CodeConflict, fmt.Sprintf("The alias %q already names an environment.", value))
		}
		return fmt.Errorf("create environment alias: %w", createErr)
	}
	// The alias resolves the values reported in its scope: environment values anywhere, segment values in its
	// environment.
	resolvedScope := unresolvedalias.EnvironmentIDIsNil()
	if segmentID != nil {
		resolvedScope = unresolvedalias.EnvironmentID(environmentID)
	}
	deleteResolved := tx.UnresolvedEnvironmentAlias.Delete().
		Where(unresolvedalias.Value(value), resolvedScope)
	if _, deleteErr := deleteResolved.Exec(ctx); deleteErr != nil {
		return fmt.Errorf("delete resolved unresolved values: %w", deleteErr)
	}
	return nil
}

func (s *EnvironmentService) CreateEnvironmentSegment(ctx context.Context, params rez.CreateEnvironmentSegmentParams) (*ent.EnvironmentSegment, error) {
	displayName := strings.TrimSpace(params.DisplayName)
	if displayName == "" {
		return nil, errs.New(errs.CodeInvalidInput, "A segment needs a display name.")
	}
	aliases, aliasesErr := s.normalizeAliases(params.Aliases)
	if aliasesErr != nil {
		return nil, aliasesErr
	}

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.EnvironmentSegment, error) {
		// Archiving a segment locks its environment for update, so under this lock the parent stays active.
		if lockErr := s.lockActiveEnvironment(ctx, tx, params.EnvironmentID); lockErr != nil {
			return nil, lockErr
		}
		if params.ParentID != nil {
			queryParent := tx.EnvironmentSegment.Query().
				Where(
					envsegment.ID(*params.ParentID),
					envsegment.EnvironmentID(params.EnvironmentID),
					envsegment.ArchivedAtIsNil(),
				)
			parentExists, parentErr := queryParent.Exist(ctx)
			if parentErr != nil {
				return nil, fmt.Errorf("query parent segment: %w", parentErr)
			}
			if !parentExists {
				return nil, errs.New(errs.CodeInvalidInput, "The parent segment does not exist, is archived, or is in another environment.")
			}
		}

		createSegment := tx.EnvironmentSegment.Create().
			SetEnvironmentID(params.EnvironmentID).
			SetNillableParentID(params.ParentID).
			SetDisplayName(displayName)
		created, createErr := createSegment.Save(ctx)
		if createErr != nil {
			return nil, fmt.Errorf("create segment: %w", createErr)
		}
		for _, value := range aliases {
			if addErr := s.addAlias(ctx, tx, params.EnvironmentID, &created.ID, value); addErr != nil {
				return nil, addErr
			}
		}
		return s.getSegment(ctx, tx, created.ID)
	})
}

func (s *EnvironmentService) RenameEnvironmentSegment(ctx context.Context, id uuid.UUID, displayName string) (*ent.EnvironmentSegment, error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return nil, errs.New(errs.CodeInvalidInput, "A segment needs a display name.")
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.EnvironmentSegment, error) {
		rename := tx.EnvironmentSegment.UpdateOneID(id).
			Where(envsegment.ArchivedAtIsNil()).
			SetDisplayName(displayName)
		if renameErr := rename.Exec(ctx); renameErr != nil {
			return nil, fmt.Errorf("rename segment: %w", renameErr)
		}
		return s.getSegment(ctx, tx, id)
	})
}

// ArchiveEnvironmentSegment archives the segment and every segment beneath it, deleting their aliases so the
// values can name others.
func (s *EnvironmentService) ArchiveEnvironmentSegment(ctx context.Context, id uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		querySegment := tx.EnvironmentSegment.Query().
			Where(envsegment.ID(id), envsegment.ArchivedAtIsNil())
		segment, getErr := querySegment.Only(ctx)
		if getErr != nil {
			return fmt.Errorf("get segment: %w", getErr)
		}
		// Creating a segment or adding an alias takes a share lock on the environment, so this lock keeps a
		// child or an alias from being added beneath the segment while its subtree is archived.
		lockEnvironment := tx.Environment.Query().
			Where(environment.ID(segment.EnvironmentID), environment.ArchivedAtIsNil()).
			ForUpdate()
		if _, lockErr := lockEnvironment.Only(ctx); lockErr != nil {
			return fmt.Errorf("lock environment: %w", lockErr)
		}

		querySegments := tx.EnvironmentSegment.Query().
			Where(envsegment.EnvironmentID(segment.EnvironmentID), envsegment.ArchivedAtIsNil())
		segments, segmentsErr := querySegments.All(ctx)
		if segmentsErr != nil {
			return fmt.Errorf("query segments: %w", segmentsErr)
		}
		archived := s.subtree(segments, id)

		deleteAliases := tx.EnvironmentAlias.Delete().
			Where(envalias.EnvironmentSegmentIDIn(archived...))
		if _, deleteErr := deleteAliases.Exec(ctx); deleteErr != nil {
			return fmt.Errorf("delete segment aliases: %w", deleteErr)
		}
		now := s.clock.Now()
		archiveSegments := tx.EnvironmentSegment.Update().
			Where(envsegment.IDIn(archived...), envsegment.ArchivedAtIsNil()).
			SetArchivedAt(now)
		if archiveErr := archiveSegments.Exec(ctx); archiveErr != nil {
			return fmt.Errorf("archive segments: %w", archiveErr)
		}
		// Saving a health profile share-locks the environment, so no check is confined to the archived segments
		// meanwhile.
		health := entityHealthLifecycle{tx: tx, at: now}
		invalidation := schematypes.EntityHealthBindingSegmentArchived
		if invalidateErr := health.invalidate(ctx, invalidation, ehc.EnvironmentSegmentIDIn(archived...)); invalidateErr != nil {
			return fmt.Errorf("invalidate segment health checks: %w", invalidateErr)
		}
		return nil
	})
}

// subtree returns the segment and every segment beneath it, among an environment's segments.
func (s *EnvironmentService) subtree(segments []*ent.EnvironmentSegment, rootID uuid.UUID) []uuid.UUID {
	children := map[uuid.UUID][]uuid.UUID{}
	for _, segment := range segments {
		if segment.ParentID != nil {
			children[*segment.ParentID] = append(children[*segment.ParentID], segment.ID)
		}
	}
	ids := []uuid.UUID{rootID}
	for i := 0; i < len(ids); i++ {
		ids = append(ids, children[ids[i]]...)
	}
	return ids
}

func (s *EnvironmentService) AddEnvironmentSegmentAlias(ctx context.Context, segmentID uuid.UUID, value string) (*ent.EnvironmentSegment, error) {
	alias, aliasErr := s.normalizeAlias(value)
	if aliasErr != nil {
		return nil, aliasErr
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.EnvironmentSegment, error) {
		querySegment := tx.EnvironmentSegment.Query().
			Where(envsegment.ID(segmentID), envsegment.ArchivedAtIsNil())
		segment, getErr := querySegment.Only(ctx)
		if getErr != nil {
			if ent.IsNotFound(getErr) {
				return nil, errs.New(errs.CodeInvalidInput, "The segment does not exist or is archived.")
			}
			return nil, fmt.Errorf("get segment: %w", getErr)
		}
		if lockErr := s.lockActiveEnvironment(ctx, tx, segment.EnvironmentID); lockErr != nil {
			return nil, lockErr
		}
		// Read again under the lock: an archive that committed before it took the lock is now visible.
		queryActive := tx.EnvironmentSegment.Query().
			Where(envsegment.ID(segmentID), envsegment.ArchivedAtIsNil())
		stillActive, activeErr := queryActive.Exist(ctx)
		if activeErr != nil {
			return nil, fmt.Errorf("query segment: %w", activeErr)
		}
		if !stillActive {
			return nil, errs.New(errs.CodeInvalidInput, "The segment does not exist or is archived.")
		}
		if addErr := s.addAlias(ctx, tx, segment.EnvironmentID, &segmentID, alias); addErr != nil {
			return nil, addErr
		}
		return s.getSegment(ctx, tx, segmentID)
	})
}

// normalizeAliases normalizes alias values, dropping duplicates, in sorted order.
func (s *EnvironmentService) normalizeAliases(values []string) ([]string, error) {
	aliases := mapset.NewThreadUnsafeSet[string]()
	for _, value := range values {
		alias, aliasErr := s.normalizeAlias(value)
		if aliasErr != nil {
			return nil, aliasErr
		}
		aliases.Add(alias)
	}
	sorted := aliases.ToSlice()
	slices.Sort(sorted)
	return sorted, nil
}

// normalizeAlias normalizes an alias value, refusing one that normalizes to nothing or is too long.
func (s *EnvironmentService) normalizeAlias(value string) (string, error) {
	alias := projections.NormalizeString(value)
	if alias == "" {
		return "", errs.New(errs.CodeInvalidInput, "An alias needs a letter or digit.")
	}
	if len(alias) > maxEnvironmentAliasLength {
		return "", errs.New(errs.CodeInvalidInput, fmt.Sprintf("An alias is at most %d characters.", maxEnvironmentAliasLength))
	}
	return alias, nil
}

func (s *EnvironmentService) get(ctx context.Context, tx *ent.Client, id uuid.UUID) (*ent.Environment, error) {
	query := tx.Environment.Query().
		Where(environment.ID(id))
	return s.withAliasesAndSegments(query).Only(ctx)
}

func (s *EnvironmentService) getSegment(ctx context.Context, tx *ent.Client, id uuid.UUID) (*ent.EnvironmentSegment, error) {
	return tx.EnvironmentSegment.Query().
		Where(envsegment.ID(id)).
		WithAliases(func(q *ent.EnvironmentAliasQuery) {
			q.Order(envalias.ByValue())
		}).
		Only(ctx)
}

func (s *EnvironmentService) GetIntegrationEnvironmentSettings(ctx context.Context, integrationID uuid.UUID) (*rez.IntegrationEnvironmentSettings, error) {
	if checkErr := s.checkReportsEnvironments(ctx, integrationID); checkErr != nil {
		return nil, checkErr
	}
	return s.loadIntegrationSettings(ctx, integrationID)
}

func (s *EnvironmentService) SetIntegrationDefaultEnvironment(ctx context.Context, integrationID uuid.UUID, environmentID *uuid.UUID) (*rez.IntegrationEnvironmentSettings, error) {
	if checkErr := s.checkReportsEnvironments(ctx, integrationID); checkErr != nil {
		return nil, checkErr
	}

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*rez.IntegrationEnvironmentSettings, error) {
		if environmentID == nil {
			clearDefault := tx.Integration.UpdateOneID(integrationID).ClearDefaultEnvironmentID()
			if clearErr := clearDefault.Exec(ctx); clearErr != nil {
				return nil, fmt.Errorf("clear integration default: %w", clearErr)
			}
			return s.loadIntegrationSettings(ctx, integrationID)
		}

		if lockErr := s.lockActiveEnvironment(ctx, tx, *environmentID); lockErr != nil {
			return nil, lockErr
		}
		setDefault := tx.Integration.UpdateOneID(integrationID).SetDefaultEnvironmentID(*environmentID)
		if setErr := setDefault.Exec(ctx); setErr != nil {
			return nil, fmt.Errorf("set integration default: %w", setErr)
		}

		// Events that report no environment now resolve to the default. Events reporting an invalid value
		// share the empty value and record it again.
		resolvedByDefault := tx.UnresolvedEnvironmentAlias.Delete().
			Where(unresolvedalias.IntegrationID(integrationID), unresolvedalias.EnvironmentIDIsNil(), unresolvedalias.Value(""))
		if _, deleteErr := resolvedByDefault.Exec(ctx); deleteErr != nil {
			return nil, fmt.Errorf("delete resolved unresolved values: %w", deleteErr)
		}
		return s.loadIntegrationSettings(ctx, integrationID)
	})
}

func (s *EnvironmentService) checkReportsEnvironments(ctx context.Context, integrationID uuid.UUID) error {
	installed, getErr := s.integrations.GetInstalledIntegration(ctx, integrationID)
	if getErr != nil {
		return fmt.Errorf("get installed integration: %w", getErr)
	}
	if !slices.Contains(installed.Capabilities(), integrations.CapabilityEnvironments) {
		return fmt.Errorf("%w: %s does not report environments", integrations.ErrCapabilityNotSupported, installed.Integration().Name)
	}
	return nil
}

// lockActiveEnvironment takes a share lock on the environment a default or alias names, which archiving waits
// for. An archived environment is not found.
func (s *EnvironmentService) lockActiveEnvironment(ctx context.Context, tx *ent.Client, id uuid.UUID) error {
	lockEnvironment := tx.Environment.Query().
		Where(environment.ID(id), environment.ArchivedAtIsNil()).
		ForShare()
	if _, lockErr := lockEnvironment.Only(ctx); lockErr != nil {
		if ent.IsNotFound(lockErr) {
			return errs.New(errs.CodeInvalidInput, "The environment does not exist or is archived.")
		}
		return fmt.Errorf("lock environment: %w", lockErr)
	}
	return nil
}

func (s *EnvironmentService) loadIntegrationSettings(ctx context.Context, integrationID uuid.UUID) (*rez.IntegrationEnvironmentSettings, error) {
	client := s.db.Client(ctx)
	settings := &rez.IntegrationEnvironmentSettings{}

	installed, getErr := client.Integration.Get(ctx, integrationID)
	if getErr != nil {
		return nil, fmt.Errorf("get integration: %w", getErr)
	}
	settings.DefaultEnvironmentID = installed.DefaultEnvironmentID

	queryUnresolved := client.UnresolvedEnvironmentAlias.Query().
		Where(unresolvedalias.IntegrationID(integrationID)).
		Order(unresolvedalias.ByLastSeenAt(sql.OrderDesc()), unresolvedalias.ByID(sql.OrderDesc()))
	unresolved, unresolvedErr := queryUnresolved.All(ctx)
	if unresolvedErr != nil {
		return nil, fmt.Errorf("query unresolved values: %w", unresolvedErr)
	}
	settings.Unresolved = unresolved

	queryActivity := client.IntegrationActivity.Query().
		Where(intgactivity.IntegrationID(integrationID))
	activity, activityErr := queryActivity.Only(ctx)
	if activityErr != nil {
		if !ent.IsNotFound(activityErr) {
			return nil, fmt.Errorf("query integration activity: %w", activityErr)
		}
	}
	if activity != nil {
		settings.UnresolvedEvents = activity.UnresolvedEnvironmentEvents
	}

	return settings, nil
}

// segmentTrees loads environments' segment trees, archived segments included since facts keep referring to
// them, each environment once. Services that relate or name facts by segment make one per read.
type segmentTrees struct {
	db    rez.Database
	trees map[uuid.UUID]*environments.SegmentTree
}

func newSegmentTrees(db rez.Database) *segmentTrees {
	return &segmentTrees{db: db, trees: map[uuid.UUID]*environments.SegmentTree{}}
}

func (t *segmentTrees) get(ctx context.Context, environmentID uuid.UUID) (*environments.SegmentTree, error) {
	if tree, loaded := t.trees[environmentID]; loaded {
		return tree, nil
	}
	querySegments := t.db.Client(ctx).EnvironmentSegment.Query().
		Where(envsegment.EnvironmentID(environmentID)).
		Order(envsegment.ByCreatedAt(), envsegment.ByID())
	segments, queryErr := querySegments.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query environment segments: %w", queryErr)
	}
	tree := environments.NewSegmentTree(environmentID, segments)
	t.trees[environmentID] = tree
	return tree, nil
}
