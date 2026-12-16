package db

import (
	"context"
	"encoding/json"
	"fmt"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	eha "github.com/rezible/rezible/ent/entityhealthassessment"
	ehp "github.com/rezible/rezible/ent/entityhealthprofile"
	"github.com/rezible/rezible/ent/environment"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/entityhealth"
	"github.com/rezible/rezible/pkg/errs"
)

func (s *EntityHealthService) GetEntityHealth(ctx context.Context, scope rez.EntityHealthScopeParams) (*rez.EntityHealth, error) {
	client := s.db.Client(ctx)
	resolved, env, scopeErr := s.readScope(ctx, client, scope)
	if scopeErr != nil {
		return nil, scopeErr
	}
	profile, profileErr := s.currentProfile(ctx, client, resolved)
	if profileErr != nil {
		return nil, profileErr
	}
	input := entityhealth.HealthInput{
		Profile:     entityhealth.ProfileStateOf(profile),
		Environment: entityhealth.EnvironmentStateOf(env),
	}
	if profile != nil {
		for _, check := range profile.Edges.Checks {
			checkInput, inputErr := s.checkInput(ctx, client, profile, env, check)
			if inputErr != nil {
				return nil, inputErr
			}
			input.Checks = append(input.Checks, checkInput)
		}
	}
	health := input.HealthAt(s.clock.Now())
	health.Scope = resolved
	health.Profile = profile
	return &health, nil
}

func (s *EntityHealthService) ListEntityHealthAssessments(ctx context.Context, params rez.ListEntityHealthAssessmentsParams) (*ent.ListResult[ent.EntityHealthAssessment], error) {
	client := s.db.Client(ctx)
	resolved, _, scopeErr := s.readScope(ctx, client, params.Scope)
	if scopeErr != nil {
		return nil, scopeErr
	}
	query := client.EntityHealthAssessment.Query().
		Where(
			eha.EnvironmentID(resolved.EnvironmentID),
			eha.HasProfileWith(ehp.KnowledgeEntityID(resolved.EntityID), ehp.EnvironmentID(resolved.EnvironmentID)),
		).
		Order(eha.ByEvidenceAt(sql.OrderDesc()), eha.ByRecordedAt(sql.OrderDesc()), eha.ByID(sql.OrderDesc())).
		WithCheck()
	if params.CheckID != nil {
		query.Where(eha.CheckID(*params.CheckID))
	}
	return ent.DoListQuery[ent.EntityHealthAssessment, *ent.EntityHealthAssessmentQuery](ctx, query, params.ListParams)
}

func (s *EntityHealthService) GetEntityHealthAssessment(ctx context.Context, id uuid.UUID) (*rez.EntityHealthAssessmentDetail, error) {
	queryAssessment := s.db.Client(ctx).EntityHealthAssessment.Query().
		Where(eha.ID(id)).
		WithCheck().
		WithProviderRead()
	assessment, queryErr := queryAssessment.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, errs.New(errs.CodeNotFound, "The health assessment does not exist.")
		}
		return nil, fmt.Errorf("get entity health assessment: %w", queryErr)
	}
	detail := &rez.EntityHealthAssessmentDetail{Assessment: assessment}
	if read := assessment.Edges.ProviderRead; read != nil {
		var record requestErrorRatioReadRecord
		if decodeErr := json.Unmarshal(read.Read, &record); decodeErr != nil {
			return nil, fmt.Errorf("decode entity health provider read: %w", decodeErr)
		}
		evidence := record.evidence()
		detail.Evidence = &evidence
	}
	return detail, nil
}

func (s *EntityHealthService) GetEntityHealthProfile(ctx context.Context, scope rez.EntityHealthScopeParams) (*rez.EntityHealthProfileView, error) {
	if _, managerErr := s.manager(ctx); managerErr != nil {
		return nil, managerErr
	}
	client := s.db.Client(ctx)
	resolved, env, scopeErr := s.readScope(ctx, client, scope)
	if scopeErr != nil {
		return nil, scopeErr
	}
	profile, profileErr := s.queryProfile(client, resolved.EntityID, resolved.EnvironmentID).
		WithChecks(s.currentChecks).
		Only(ctx)
	if profileErr != nil && !ent.IsNotFound(profileErr) {
		return nil, fmt.Errorf("get entity health profile: %w", profileErr)
	}
	view := &rez.EntityHealthProfileView{
		Scope:            resolved,
		Profile:          profile,
		Environment:      env,
		InvalidBindings:  make(map[uuid.UUID]schematypes.EntityHealthBindingInvalidation),
		MaxEnabledChecks: entityhealth.MaxEnabledChecks,
	}
	if profile != nil {
		for _, check := range profile.Edges.Checks {
			invalidation, bindingErr := s.bindingInvalidation(ctx, client, profile, env, check)
			if bindingErr != nil {
				return nil, bindingErr
			}
			if invalidation != "" {
				view.InvalidBindings[check.ID] = invalidation
			}
		}
	}
	otherEnabled, countErr := s.countOtherEnabledChecks(ctx, client, profile)
	if countErr != nil {
		return nil, countErr
	}
	view.OtherEnabledChecks = otherEnabled
	return view, nil
}

// readScope resolves the entity, after any merge, and the environment, archived or not, in the current tenant.
func (s *EntityHealthService) readScope(ctx context.Context, client *ent.Client, scope rez.EntityHealthScopeParams) (rez.EntityHealthScopeParams, *ent.Environment, error) {
	if scopeErr := s.validateScope(scope); scopeErr != nil {
		return scope, nil, scopeErr
	}
	entityID, canonicalErr := ent.CanonicalKnowledgeEntityID(ctx, client, scope.EntityID)
	if canonicalErr != nil {
		return scope, nil, fmt.Errorf("resolve entity: %w", canonicalErr)
	}
	exists, existsErr := client.KnowledgeEntity.Query().
		Where(kne.ID(entityID)).
		Exist(ctx)
	if existsErr != nil {
		return scope, nil, fmt.Errorf("query entity: %w", existsErr)
	}
	if !exists {
		return scope, nil, errs.New(errs.CodeNotFound, "The entity does not exist.")
	}
	env, envErr := client.Environment.Query().
		Where(environment.ID(scope.EnvironmentID)).
		Only(ctx)
	if envErr != nil {
		if ent.IsNotFound(envErr) {
			return scope, nil, errs.New(errs.CodeNotFound, "The environment does not exist.")
		}
		return scope, nil, fmt.Errorf("get environment: %w", envErr)
	}
	return rez.EntityHealthScopeParams{EntityID: entityID, EnvironmentID: env.ID}, env, nil
}

// currentProfile is the entity's profile in the environment with its current checks: the one not retired, or else
// the latest a merge retired; nil when it has none.
func (s *EntityHealthService) currentProfile(ctx context.Context, client *ent.Client, scope rez.EntityHealthScopeParams) (*ent.EntityHealthProfile, error) {
	queryProfile := client.EntityHealthProfile.Query().
		Where(ehp.KnowledgeEntityID(scope.EntityID), ehp.EnvironmentID(scope.EnvironmentID)).
		Order(ehp.ByRetiredAt(sql.OrderNullsFirst(), sql.OrderDesc()), ehp.ByID()).
		WithChecks(s.currentChecks)
	profile, queryErr := queryProfile.First(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("get entity health profile: %w", queryErr)
	}
	return profile, nil
}

// checkInput loads what a check's status is derived from: whether its binding is known to be invalid now, and its
// latest assessment by evidence time in the profile's current version.
func (s *EntityHealthService) checkInput(ctx context.Context, client *ent.Client, profile *ent.EntityHealthProfile, env *ent.Environment, check *ent.EntityHealthCheck) (entityhealth.CheckInput, error) {
	invalidation, bindingErr := s.bindingInvalidation(ctx, client, profile, env, check)
	if bindingErr != nil {
		return entityhealth.CheckInput{}, bindingErr
	}
	queryLatest := client.EntityHealthAssessment.Query().
		Where(eha.CheckID(check.ID), eha.ProfileID(profile.ID), eha.ProfileVersion(profile.Version)).
		Order(eha.ByEvidenceAt(sql.OrderDesc()))
	latest, latestErr := queryLatest.First(ctx)
	if latestErr != nil && !ent.IsNotFound(latestErr) {
		return entityhealth.CheckInput{}, fmt.Errorf("get latest health assessment: %w", latestErr)
	}
	return entityhealth.CheckInput{Check: check, BindingInvalid: invalidation != "", Latest: latest}, nil
}

// bindingInvalidation is why the check's binding is known to be invalid: as recorded, or as its segment and
// installation show now without a provider call. It is empty for a valid binding. A binding found invalid here is
// not recorded; the next poll or configuration change records it.
func (s *EntityHealthService) bindingInvalidation(ctx context.Context, client *ent.Client, profile *ent.EntityHealthProfile, env *ent.Environment, check *ent.EntityHealthCheck) (schematypes.EntityHealthBindingInvalidation, error) {
	if check.Invalidation != nil {
		return *check.Invalidation, nil
	}
	target := &entityHealthPollTarget{profile: profile, check: check, environment: env, installationID: check.IntegrationID}
	_, invalidation, bindingErr := s.currentBinding(ctx, client, target)
	if bindingErr != nil {
		return "", fmt.Errorf("check health binding: %w", bindingErr)
	}
	return invalidation, nil
}
