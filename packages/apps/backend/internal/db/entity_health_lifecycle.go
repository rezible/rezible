package db

import (
	"context"
	"fmt"
	"time"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	"github.com/rezible/rezible/ent"
	ehc "github.com/rezible/rezible/ent/entityhealthcheck"
	ehp "github.com/rezible/rezible/ent/entityhealthprofile"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
)

// entityHealthLifecycle applies the eligibility changes other writers make to entity health, at one time, in their
// transaction. A disabled or retired profile gains a version, which revokes its checks' claims and resets their
// current evidence; an invalidated check stops polling until it is verified and confirmed again. Assessments are
// never changed.
type entityHealthLifecycle struct {
	tx *ent.Client
	at time.Time
}

// disable disables the enabled profiles matching where. The caller holds the lock that orders it with enabling:
// the profiles' environment or entity.
func (l entityHealthLifecycle) disable(ctx context.Context, where ...predicate.EntityHealthProfile) error {
	lockProfiles := l.tx.EntityHealthProfile.Query().
		Where(append(where, ehp.Enabled(true))...).
		Order(ehp.ByID()).
		ForUpdate()
	profileIDs, lockErr := lockProfiles.IDs(ctx)
	if lockErr != nil {
		return fmt.Errorf("lock health profiles: %w", lockErr)
	}
	if len(profileIDs) == 0 {
		return nil
	}
	disableProfiles := l.tx.EntityHealthProfile.Update().
		Where(ehp.IDIn(profileIDs...)).
		AddVersion(1).
		SetEnabled(false).
		ClearActivatedAt()
	if disableErr := disableProfiles.Exec(ctx); disableErr != nil {
		return fmt.Errorf("disable health profiles: %w", disableErr)
	}
	return l.stopChecks(ctx, ehc.ProfileIDIn(profileIDs...))
}

// merge moves the merged entity's profiles to the survivor's terms before the merge re-points them: each is
// disabled and its checks need fresh attribution, and one in an environment where the survivor already has a profile
// is retired, keeping the survivor's configuration. It returns how many it retired. The caller holds both entities
// FOR UPDATE.
func (l entityHealthLifecycle) merge(ctx context.Context, mergedID, survivorID uuid.UUID) (int, error) {
	lockMoving := l.tx.EntityHealthProfile.Query().
		Where(ehp.KnowledgeEntityID(mergedID), ehp.RetiredAtIsNil()).
		Order(ehp.ByID()).
		ForUpdate()
	moving, lockErr := lockMoving.All(ctx)
	if lockErr != nil {
		return 0, fmt.Errorf("lock merged entity's health profiles: %w", lockErr)
	}
	if len(moving) == 0 {
		return 0, nil
	}
	querySurvivorProfiles := l.tx.EntityHealthProfile.Query().
		Where(ehp.KnowledgeEntityID(survivorID), ehp.RetiredAtIsNil()).
		Select(ehp.FieldEnvironmentID)
	survivorProfiles, queryErr := querySurvivorProfiles.All(ctx)
	if queryErr != nil {
		return 0, fmt.Errorf("query survivor's health profiles: %w", queryErr)
	}
	configured := mapset.NewSet[uuid.UUID]()
	for _, profile := range survivorProfiles {
		configured.Add(profile.EnvironmentID)
	}

	retired := 0
	profileIDs := make([]uuid.UUID, 0, len(moving))
	for _, profile := range moving {
		profileIDs = append(profileIDs, profile.ID)
		updateProfile := l.tx.EntityHealthProfile.UpdateOne(profile).
			AddVersion(1).
			SetEnabled(false).
			ClearActivatedAt()
		if configured.Contains(profile.EnvironmentID) {
			updateProfile.SetRetiredAt(l.at)
			retired++
		}
		if updateErr := updateProfile.Exec(ctx); updateErr != nil {
			return 0, fmt.Errorf("disable merged entity's health profile: %w", updateErr)
		}
	}
	return retired, l.invalidate(ctx, schematypes.EntityHealthBindingEntityMerged, ehc.ProfileIDIn(profileIDs...))
}

// invalidate marks the current checks matching where as needing fresh verification and confirmation, revoking
// their claims. A check already invalid keeps its first reason.
func (l entityHealthLifecycle) invalidate(ctx context.Context, reason schematypes.EntityHealthBindingInvalidation, where ...predicate.EntityHealthCheck) error {
	checkIDs, lockErr := l.lockChecks(ctx, append(where, ehc.RemovedAtIsNil(), ehc.InvalidatedAtIsNil())...)
	if lockErr != nil {
		return lockErr
	}
	if len(checkIDs) == 0 {
		return nil
	}
	invalidateChecks := l.tx.EntityHealthCheck.Update().
		Where(ehc.IDIn(checkIDs...)).
		SetInvalidatedAt(l.at).
		SetInvalidation(reason).
		ClearNextDueAt().
		ClearClaimToken().
		ClearClaimExpiresAt()
	if invalidateErr := invalidateChecks.Exec(ctx); invalidateErr != nil {
		return fmt.Errorf("invalidate health checks: %w", invalidateErr)
	}
	return nil
}

// stopChecks revokes the claims of the checks matching where and leaves them not due.
func (l entityHealthLifecycle) stopChecks(ctx context.Context, where ...predicate.EntityHealthCheck) error {
	checkIDs, lockErr := l.lockChecks(ctx, where...)
	if lockErr != nil {
		return lockErr
	}
	if len(checkIDs) == 0 {
		return nil
	}
	stop := l.tx.EntityHealthCheck.Update().
		Where(ehc.IDIn(checkIDs...)).
		ClearNextDueAt().
		ClearClaimToken().
		ClearClaimExpiresAt()
	if stopErr := stop.Exec(ctx); stopErr != nil {
		return fmt.Errorf("stop health checks: %w", stopErr)
	}
	return nil
}

// lockChecks locks the checks matching where FOR UPDATE in ID order, the order a save locks its checks in, so
// writers changing several checks cannot deadlock with it.
func (l entityHealthLifecycle) lockChecks(ctx context.Context, where ...predicate.EntityHealthCheck) ([]uuid.UUID, error) {
	lockChecks := l.tx.EntityHealthCheck.Query().
		Where(where...).
		Order(ehc.ByID()).
		ForUpdate()
	checkIDs, lockErr := lockChecks.IDs(ctx)
	if lockErr != nil {
		return nil, fmt.Errorf("lock health checks: %w", lockErr)
	}
	return checkIDs, nil
}
