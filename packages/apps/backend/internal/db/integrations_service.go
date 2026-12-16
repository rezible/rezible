package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"entgo.io/ent/dialect/sql"
	mapset "github.com/deckarep/golang-set/v2"
	"github.com/firebase/genkit/go/ai"
	"github.com/google/uuid"
	iesr "github.com/rezible/rezible/ent/integrationeventsyncrun"
	iuis "github.com/rezible/rezible/ent/integrationuserinstallstate"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/riverqueue/river"
	"golang.org/x/oauth2"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ehc "github.com/rezible/rezible/ent/entityhealthcheck"
	in "github.com/rezible/rezible/ent/integration"
	"github.com/rezible/rezible/ent/organization"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/frontend"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/jobs"
)

type IntegrationInstallationsService struct {
	db rez.Database
}

func NewIntegrationInstallationsService(db rez.Database) (*IntegrationInstallationsService, error) {
	return &IntegrationInstallationsService{db: db}, nil
}

func (s *IntegrationInstallationsService) LookupInstallation(ctx context.Context, params rez.LookupInstallationParams) (*ent.Integration, error) {
	selection, selectionErr := s.installationSelection(params)
	if selectionErr != nil {
		return nil, selectionErr
	}
	return s.db.Client(ctx).Integration.Query().
		Where(selection...).
		Only(ctx)
}

// installationSelection is the query selecting the installation of the params' lookup form.
func (s *IntegrationInstallationsService) installationSelection(params rez.LookupInstallationParams) ([]predicate.Integration, error) {
	hasID, hasName, hasAuthorization := params.ID != uuid.Nil, params.Name != "", params.AuthorizationID != uuid.Nil
	hasRef, hasTokenHash := params.ProviderInstallationRef != "", len(params.WebhookTokenHash) > 0
	switch {
	case hasID && !hasName && !hasAuthorization && !hasRef && !hasTokenHash:
		return []predicate.Integration{in.ID(params.ID)}, nil
	case hasID && hasName && !hasAuthorization && !hasRef && !hasTokenHash:
		return []predicate.Integration{in.ID(params.ID), in.Name(params.Name)}, nil
	case hasID && hasAuthorization && !hasName && !hasRef && !hasTokenHash:
		return []predicate.Integration{in.ID(params.ID), in.AuthorizationID(params.AuthorizationID)}, nil
	case hasName && hasRef && !hasID && !hasAuthorization && !hasTokenHash:
		return []predicate.Integration{in.Name(params.Name), in.ProviderInstallationRef(params.ProviderInstallationRef)}, nil
	case hasName && hasTokenHash && !hasID && !hasAuthorization && !hasRef:
		return []predicate.Integration{in.Name(params.Name), in.WebhookTokenHash(params.WebhookTokenHash)}, nil
	}
	return nil, fmt.Errorf("%w: incomplete or conflicting installation lookup", errs.ErrInvalidInput)
}

func (s *IntegrationInstallationsService) ListInstallations(ctx context.Context) ([]*ent.Integration, error) {
	return s.db.Client(ctx).Integration.Query().All(ctx)
}

// DeleteInstallation deletes the installation, first invalidating the entity health checks bound to it so their
// claims are revoked and they need fresh verification against another installation. With an authorization ID, an
// installation that has since been set up again, or is already deleted, is left alone.
func (s *IntegrationInstallationsService) DeleteInstallation(ctx context.Context, id uuid.UUID, authorizationID *uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		// A health save locks the installations its checks read before their rows, so the installation is locked
		// before its checks here too.
		lockInstallation := tx.Integration.Query().
			Where(in.ID(id)).
			ForUpdate()
		locked, lockErr := lockInstallation.Only(ctx)
		if lockErr != nil {
			if ent.IsNotFound(lockErr) && authorizationID != nil {
				return nil
			}
			return lockErr
		}
		if authorizationID != nil && locked.AuthorizationID != *authorizationID {
			return nil
		}
		health := entityHealthLifecycle{tx: tx, at: time.Now()}
		invalidation := schematypes.EntityHealthBindingIntegrationRemoved
		if invalidateErr := health.invalidate(ctx, invalidation, ehc.IntegrationID(id)); invalidateErr != nil {
			return fmt.Errorf("invalidate installation health checks: %w", invalidateErr)
		}
		return tx.Integration.DeleteOneID(id).Exec(ctx)
	})
}

// setupStateLifetime is how long a user has to finish setting up an integration.
const setupStateLifetime = 10 * time.Minute

// errSetupStateInvalid refuses a setup whose state is unknown, expired or already used.
var errSetupStateInvalid = errs.New(errs.CodeInvalidInput, "This setup link has expired or was already used. Start the setup again.")

type IntegrationsService struct {
	db            rez.Database
	jobs          rez.JobService
	installations *IntegrationInstallationsService
	registry      *integrations.Registry

	oauthRedirectUrlBase *url.URL
	webhookUrlBase       *url.URL
}

func NewIntegrationsService(cfg rez.Config, links frontend.Links, db rez.Database, jobSvc rez.JobService, installations *IntegrationInstallationsService, reg *integrations.Registry) (*IntegrationsService, error) {
	redirectUrl, redirectUrlErr := url.Parse(links.Connect())
	if redirectUrlErr != nil {
		return nil, fmt.Errorf("invalid oauth callback url: %w", redirectUrlErr)
	}

	webhookUrl, webhookUrlErr := url.Parse("https://" + cfg.App.ApiDomain)
	if webhookUrlErr != nil {
		return nil, fmt.Errorf("invalid api domain: %w", webhookUrlErr)
	}

	s := &IntegrationsService{
		db:                   db,
		jobs:                 jobSvc,
		installations:        installations,
		registry:             reg,
		oauthRedirectUrlBase: redirectUrl,
		webhookUrlBase:       webhookUrl.JoinPath(cfg.HttpServer.BasePath, "webhooks"),
	}

	return s, nil
}

func (s *IntegrationsService) ListInstallable(ctx context.Context) ([]rez.IntegrationDefinition, error) {
	state, stateErr := s.getInstallState(ctx)
	if stateErr != nil {
		return nil, fmt.Errorf("get install state: %w", stateErr)
	}

	available := s.registry.GetAvailable()
	installable := make([]rez.IntegrationDefinition, 0, len(available))
	for _, p := range available {
		if requirementsErr := s.checkInstallRequirements(p, state); requirementsErr == nil {
			installable = append(installable, p)
		}
	}
	return installable, nil
}

func (s *IntegrationsService) GetIntegrationDisplayName(_ context.Context, name string) string {
	return integrationNames{registry: s.registry}.displayName(name)
}

// integrationNames reads integrations' display names from the registry. A nil registry has no integrations.
type integrationNames struct {
	registry *integrations.Registry
}

// displayName returns the display name of the named registered integration, or empty when none is registered
// by that name.
func (n integrationNames) displayName(name string) string {
	if n.registry == nil {
		return ""
	}
	def, getErr := n.registry.Get(name)
	if getErr != nil {
		return ""
	}
	return def.DisplayName()
}

func (s *IntegrationsService) getInstallState(ctx context.Context) (*integrations.IntegrationInstallState, error) {
	installed, listErr := s.ListAllInstalled(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list installed: %w", listErr)
	}

	prefs, prefsErr := s.db.Client(ctx).OrganizationPreferences.Query().Only(ctx)
	if prefsErr != nil {
		if !ent.IsNotFound(prefsErr) {
			return nil, fmt.Errorf("query organization preferences: %w", prefsErr)
		}
	}

	return &integrations.IntegrationInstallState{
		Installed:   installed,
		Preferences: prefs,
	}, nil
}

func (s *IntegrationsService) checkInstallRequirements(p rez.IntegrationDefinition, state *integrations.IntegrationInstallState) error {
	ri, hasRequirements := p.(integrations.IntegrationWithInstallRequirements)
	if !hasRequirements {
		return nil
	}
	if requirementsErr := ri.CheckInstallRequirements(state); requirementsErr != nil {
		// A requirement's own public message, when it has one, comes before the generic conflict.
		return fmt.Errorf("%w: %w", requirementsErr, errs.ErrConflict)
	}
	return nil
}

// checkCanInstallNew applies installation limits and requirements to a new installation for the target.
// Updating an existing installation for the same provider target is always allowed.
func (s *IntegrationsService) checkCanInstallNew(ctx context.Context, p rez.IntegrationDefinition, target rez.ProviderResourceRef) error {
	state, stateErr := s.getInstallState(ctx)
	if stateErr != nil {
		return fmt.Errorf("get install state: %w", stateErr)
	}
	state.Target = &target

	if maxInstalls := p.MaxInstalls(); maxInstalls != nil {
		installCount := 0
		for _, ii := range state.Installed {
			if ii.Integration().Name == p.Name() {
				installCount++
			}
		}
		if installCount >= *maxInstalls {
			return fmt.Errorf("%w: %s allows at most %d installation(s)", errs.ErrConflict, p.DisplayName(), *maxInstalls)
		}
	}

	return s.checkInstallRequirements(p, state)
}

// ListAllInstalled loads each installation with its activity.
func (s *IntegrationsService) ListAllInstalled(ctx context.Context) ([]rez.InstalledIntegration, error) {
	intgs, listErr := s.db.Client(ctx).Integration.Query().
		WithActivity().
		All(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("query: %w", listErr)
	}
	cfgIs := make([]rez.InstalledIntegration, len(intgs))
	for i, intg := range intgs {
		ci, ciErr := s.AsInstalledIntegration(intg)
		if ciErr != nil {
			return nil, fmt.Errorf("as installed integration: %w", ciErr)
		}
		cfgIs[i] = ci
	}
	return cfgIs, nil
}

func (s *IntegrationsService) ResolveInstalled(ctx context.Context) ([]rez.InstallationResolution, error) {
	intgs, listErr := s.db.Client(ctx).Integration.Query().
		WithActivity().
		Order(in.ByCreatedAt(), in.ByID()).
		All(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("query: %w", listErr)
	}
	resolved := make([]rez.InstallationResolution, 0, len(intgs))
	for _, intg := range intgs {
		def, ii, resolveErr := s.resolveInstallation(intg)
		if errors.Is(resolveErr, integrations.ErrUnknownIntegration) {
			// An integration that is no longer registered is treated as not installed.
			continue
		}
		if resolveErr != nil {
			slog.ErrorContext(ctx, "resolve installed integration", "integration_id", intg.ID, "integration", intg.Name, "error", resolveErr)
		}
		resolved = append(resolved, rez.InstallationResolution{ID: intg.ID, Definition: def, Installation: ii, Err: resolveErr})
	}
	return resolved, nil
}

func (s *IntegrationsService) GetAvailableAgentTools(ctx context.Context, params rez.GetAvailableAiAgentToolsParams) ([]ai.Tool, error) {
	installed, listErr := s.ListAllInstalled(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list installed: %w", listErr)
	}

	pkgToolsMap, toolsErr := s.registry.GetAvailableAgentTools(ctx, installed, params)
	if toolsErr != nil {
		return nil, fmt.Errorf("get available tools: %w", toolsErr)
	}

	toolNames := mapset.NewSet[string]()
	var tools []ai.Tool
	for pkg, pkgTools := range pkgToolsMap {
		for _, tool := range pkgTools {
			toolName := tool.Name()
			if !toolNames.Add(toolName) {
				return nil, fmt.Errorf("duplicate agent tool %q from integration %s", toolName, pkg.Name())
			}
			tools = append(tools, tool)
		}
	}
	return tools, nil
}

// GetInstalledIntegration loads the installation with its activity.
func (s *IntegrationsService) GetInstalledIntegration(ctx context.Context, id uuid.UUID) (rez.InstalledIntegration, error) {
	intg, getErr := s.db.Client(ctx).Integration.Query().
		Where(in.ID(id)).
		WithActivity().
		Only(ctx)
	if getErr != nil {
		if ent.IsNotFound(getErr) {
			return nil, fmt.Errorf("%w: integration installation %s", errs.ErrNotFound, id)
		}
		return nil, fmt.Errorf("failed to get integration: %w", getErr)
	}
	return s.AsInstalledIntegration(intg)
}

func (s *IntegrationsService) LookupInstallation(ctx context.Context, params rez.LookupInstallationParams) (*ent.Integration, error) {
	return s.installations.LookupInstallation(ctx, params)
}

func (s *IntegrationsService) ListInstallations(ctx context.Context) ([]*ent.Integration, error) {
	return s.installations.ListInstallations(ctx)
}

func (s *IntegrationsService) InstallNew(ctx context.Context, name string, rawCfg []byte) (rez.InstalledIntegration, error) {
	p, pErr := s.registry.Get(name)
	if pErr != nil {
		return nil, fmt.Errorf("get integration package %s: %w", name, pErr)
	}
	// Its setup verifies the target with the provider. A configuration supplied directly proves nothing.
	if p.OAuthInstallRequired() {
		return nil, errs.New(errs.CodeInvalidInput, fmt.Sprintf("%s must be connected through its setup flow.", p.DisplayName()))
	}
	manual, isManual := p.(integrations.IntegrationWithManualInstall)
	if !isManual {
		return nil, errs.New(errs.CodeInvalidInput, fmt.Sprintf("%s cannot be installed from supplied configuration.", p.DisplayName()))
	}
	cfg, cfgErr := manual.NewInstallationConfig(rawCfg)
	if cfgErr != nil {
		return nil, fmt.Errorf("invalid installation config: %w", cfgErr)
	}
	target := rez.IntegrationInstallationTarget{DisplayName: p.DisplayName(), Config: cfg}
	installed, installErr := s.installTargets(ctx, p, []rez.IntegrationInstallationTarget{target}, nil)
	if installErr != nil {
		return nil, installErr
	}
	return installed[0], nil
}

// installTargets saves the definition's targets in one transaction, after running consume in it when given.
// Every target is validated and its saved installation resolved before the transaction commits, so a failure
// leaves nothing changed.
func (s *IntegrationsService) installTargets(ctx context.Context, p rez.IntegrationDefinition, targets []rez.IntegrationInstallationTarget, consume func(context.Context, *ent.Client) error) ([]rez.InstalledIntegration, error) {
	installed, installErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) ([]rez.InstalledIntegration, error) {
		if lockErr := s.lockOrganization(ctx, tx); lockErr != nil {
			return nil, lockErr
		}
		if consume != nil {
			if consumeErr := consume(ctx, tx); consumeErr != nil {
				return nil, consumeErr
			}
		}
		saved := make([]rez.InstalledIntegration, 0, len(targets))
		for _, target := range targets {
			ii, writeErr := s.writeTarget(ctx, tx, p, target)
			if writeErr != nil {
				return nil, fmt.Errorf("install integration target %s: %w", target.DisplayName, writeErr)
			}
			saved = append(saved, ii)
		}
		return saved, nil
	})
	if installErr != nil {
		return nil, installErr
	}
	for _, ii := range installed {
		s.queueUpdatedSync(ctx, ii.Integration().ID)
	}
	return installed, nil
}

// lockOrganization locks the tenant's organization row, so installation writes in one tenant run one at a time:
// concurrent setups cannot together exceed an installation limit or requirement, and a second setup of a new
// target finds the first's installation. It is the first lock an installation transaction takes.
func (s *IntegrationsService) lockOrganization(ctx context.Context, tx *ent.Client) error {
	tenantID, hasTenant := execution.GetContext(ctx).TenantID()
	if !hasTenant {
		return fmt.Errorf("%w: installing an integration requires a tenant", errs.ErrForbidden)
	}
	lockOrganization := tx.Organization.Query().
		Where(organization.TenantID(tenantID)).
		ForUpdate()
	if _, lockErr := lockOrganization.OnlyID(ctx); lockErr != nil {
		return fmt.Errorf("lock organization: %w", lockErr)
	}
	return nil
}

// writeTarget saves the definition's validated target in the transaction holding the organization lock. A target
// already installed keeps its ID, settings, webhook token and environments; a new one must be within the
// definition's limits and requirements. Either way the installation gets a new authorization.
func (s *IntegrationsService) writeTarget(ctx context.Context, tx *ent.Client, p rez.IntegrationDefinition, target rez.IntegrationInstallationTarget) (rez.InstalledIntegration, error) {
	ref := target.Config.InstallationTargetRef()
	if validateErr := integrations.ValidateResourceRef(ref); validateErr != nil {
		return nil, fmt.Errorf("invalid installation target: %w", validateErr)
	}
	if ref.Provider != p.Provider() || ref.ProviderNamespace != p.Name() {
		return nil, fmt.Errorf("installation target %s/%s is not of integration %s", ref.Provider, ref.ProviderNamespace, p.Name())
	}
	cfg, encErr := target.Config.Encode()
	if encErr != nil {
		return nil, fmt.Errorf("encode config: %w", encErr)
	}
	displayName := target.DisplayName
	if displayName == "" {
		displayName = p.DisplayName()
	}

	existingQuery := tx.Integration.Query().
		Where(in.Provider(p.Provider()), in.Name(p.Name()), in.ProviderInstallationRef(ref.ResourceRef))
	existing, queryErr := existingQuery.Only(ctx)
	if queryErr != nil && !ent.IsNotFound(queryErr) {
		return nil, fmt.Errorf("query existing installation: %w", queryErr)
	}
	var upsert ent.EntityMutator[*ent.Integration, *ent.IntegrationMutation]
	if existing == nil {
		if installErr := s.checkCanInstallNew(ctx, p, ref); installErr != nil {
			return nil, fmt.Errorf("check can install: %w", installErr)
		}
		upsert = tx.Integration.Create()
	} else {
		upsert = tx.Integration.UpdateOneID(existing.ID)
	}
	m := upsert.Mutation()
	m.SetProvider(p.Provider())
	m.SetName(p.Name())
	m.SetDisplayName(displayName)
	m.SetProviderInstallationRef(ref.ResourceRef)
	m.SetInstallationConfig(cfg)
	// Each setup is a new authorization: work queued under the previous one no longer runs.
	m.SetAuthorizationID(uuid.New())
	if _, exclusiveTarget := p.(integrations.IntegrationWithExclusiveTarget); exclusiveTarget {
		m.SetExclusiveTargetRef(ref.ResourceRef)
	}
	saved, saveErr := upsert.Save(ctx)
	if saveErr != nil {
		if constraint, isConstraint := s.db.IsConstraintError(saveErr); isConstraint && constraint == "integrations_exclusive_target_key" {
			return nil, errs.Wrap(saveErr, errs.CodeConflict, "This target is already connected to another Rezible organization.")
		}
		return nil, fmt.Errorf("save installation: %w", saveErr)
	}
	return s.resolveSaved(ctx, tx, p, saved, existing != nil)
}

// resolveSaved resolves a saved installation inside its transaction, so an installation its integration cannot
// resolve is never committed. An installation that changed invalidates the health checks bound off its
// datasource.
func (s *IntegrationsService) resolveSaved(ctx context.Context, tx *ent.Client, p rez.IntegrationDefinition, saved *ent.Integration, changed bool) (rez.InstalledIntegration, error) {
	ii, resolveErr := p.GetInstalledIntegration(saved)
	if resolveErr != nil {
		return nil, fmt.Errorf("resolve saved installation: %w", resolveErr)
	}
	if changed {
		if invalidateErr := s.invalidateHealthBindings(ctx, tx, saved); invalidateErr != nil {
			return nil, invalidateErr
		}
	}
	return ii, nil
}

// UpdateInstallation replaces the installation's user settings. Invalid settings change nothing.
func (s *IntegrationsService) UpdateInstallation(ctx context.Context, id uuid.UUID, userSettings []byte) (rez.InstalledIntegration, error) {
	curr, currErr := s.LookupInstallation(ctx, rez.LookupInstallationParams{ID: id})
	if currErr != nil {
		if ent.IsNotFound(currErr) {
			return nil, fmt.Errorf("%w: integration installation %s", errs.ErrNotFound, id)
		}
		return nil, fmt.Errorf("get integration: %w", currErr)
	}
	p, pErr := s.registry.Get(curr.Name)
	if pErr != nil {
		return nil, fmt.Errorf("get package for integration %s: %w", curr.Name, pErr)
	}
	if settingsErr := p.ValidateUserSettings(userSettings); settingsErr != nil {
		return nil, fmt.Errorf("invalid user settings: %w", settingsErr)
	}
	ii, updateErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (rez.InstalledIntegration, error) {
		saved, saveErr := tx.Integration.UpdateOneID(curr.ID).
			SetUserSettings(userSettings).
			Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save settings: %w", saveErr)
		}
		return s.resolveSaved(ctx, tx, p, saved, true)
	})
	if updateErr != nil {
		return nil, updateErr
	}
	s.queueUpdatedSync(ctx, ii.Integration().ID)
	return ii, nil
}

// DeleteInstalled deletes the installation and the entity health checks' claims on it.
func (s *IntegrationsService) DeleteInstalled(ctx context.Context, id uuid.UUID) error {
	return s.installations.DeleteInstallation(ctx, id, nil)
}

func (s *IntegrationsService) IssueWebhookToken(ctx context.Context, id uuid.UUID) (string, error) {
	curr, currErr := s.LookupInstallation(ctx, rez.LookupInstallationParams{ID: id})
	if currErr != nil {
		if ent.IsNotFound(currErr) {
			return "", fmt.Errorf("%w: integration installation %s", errs.ErrNotFound, id)
		}
		return "", fmt.Errorf("get integration: %w", currErr)
	}
	token, tokenHash, tokenErr := integrations.NewWebhookToken()
	if tokenErr != nil {
		return "", fmt.Errorf("new webhook token: %w", tokenErr)
	}
	setToken := s.db.Client(ctx).Integration.UpdateOneID(curr.ID).
		SetWebhookTokenHash(tokenHash)
	if updateErr := setToken.Exec(ctx); updateErr != nil {
		return "", fmt.Errorf("store webhook token: %w", updateErr)
	}
	return s.webhookUrlBase.JoinPath(curr.Name, token).String(), nil
}

func (s *IntegrationsService) AsInstalledIntegration(i *ent.Integration) (rez.InstalledIntegration, error) {
	_, ii, resolveErr := s.resolveInstallation(i)
	return ii, resolveErr
}

// resolveInstallation resolves a saved installation through its registered definition. It returns
// integrations.ErrUnknownIntegration when the integration is not registered, and the definition beside any
// other failure. A failed resolution's installation is always nil.
func (s *IntegrationsService) resolveInstallation(intg *ent.Integration) (rez.IntegrationDefinition, rez.InstalledIntegration, error) {
	def, defErr := s.registry.Get(intg.Name)
	if defErr != nil {
		return nil, nil, fmt.Errorf("failed to get integration package: %w", defErr)
	}
	ii, resolveErr := def.GetInstalledIntegration(intg)
	if resolveErr != nil {
		// A definition may return a nil pointer of its own type, which is not a nil interface.
		return def, nil, resolveErr
	}
	return def, ii, nil
}

func (s *IntegrationsService) LookupByProviderInstallationRef(ctx context.Context, name, resourceRef string) (*ent.Integration, error) {
	q := s.db.Client(ctx).Integration.Query().
		Where(in.Name(name)).
		Where(in.ProviderInstallationRef(resourceRef))
	intg, getErr := q.Only(ctx)
	if getErr != nil {
		if ent.IsNotFound(getErr) {
			return nil, getErr
		}
		return nil, fmt.Errorf("failed to get integration: %w", getErr)
	}
	return intg, nil
}

// queueUpdatedSync queues a sync of the saved installation's sources.
func (s *IntegrationsService) queueUpdatedSync(ctx context.Context, id uuid.UUID) {
	// TODO: check updated fields?
	if s.jobs == nil {
		return
	}
	args := jobs.SyncIntegrationSourceEvents{
		IntegrationId: id,
		SyncReason:    "updated",
	}
	if _, jobErr := s.jobs.Insert(ctx, args, nil); jobErr != nil {
		slog.ErrorContext(ctx, "failed to insert sync job", "error", jobErr, "integration_id", id)
	}
}

// invalidateHealthBindings invalidates the entity health checks bound to the installation whose verified datasource
// it no longer reads, so reconnecting it cannot revive their evidence.
func (s *IntegrationsService) invalidateHealthBindings(ctx context.Context, tx *ent.Client, intg *ent.Integration) error {
	queryChecks := tx.EntityHealthCheck.Query().
		Where(ehc.IntegrationID(intg.ID), ehc.RemovedAtIsNil(), ehc.InvalidatedAtIsNil())
	checks, queryErr := queryChecks.All(ctx)
	if queryErr != nil {
		return fmt.Errorf("query installation health checks: %w", queryErr)
	}
	if len(checks) == 0 {
		return nil
	}
	// An installation that cannot say which datasource it reads reads none.
	var datasource string
	if installed, installedErr := s.AsInstalledIntegration(intg); installedErr == nil {
		if reader, isReader := installed.(integrations.WatchMetricReader); isReader {
			if current, datasourceErr := reader.WatchDatasource(); datasourceErr == nil {
				datasource = current
			}
		}
	}
	var changed []uuid.UUID
	for _, check := range checks {
		if objective := check.Config.RequestErrorRatio; objective == nil || objective.Datasource != datasource {
			changed = append(changed, check.ID)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	health := entityHealthLifecycle{tx: tx, at: time.Now()}
	return health.invalidate(ctx, schematypes.EntityHealthBindingDatasourceChanged, ehc.IDIn(changed...))
}

func (s *IntegrationsService) deleteUserInstallationState(ctx context.Context, userId uuid.UUID, intgName string) error {
	del := s.db.Client(ctx).IntegrationUserInstallState.Delete().
		Where(iuis.And(iuis.UserIDEQ(userId), iuis.IntegrationName(intgName)))
	_, deleteErr := del.Exec(ctx)
	return deleteErr
}

func (s *IntegrationsService) makeUserOAuthInstallationState(ctx context.Context, userId uuid.UUID, intgName string) (string, error) {
	state := uuid.New().String()
	createFreshStateFn := func(ctx context.Context, client *ent.Client) (string, error) {
		if delErr := s.deleteUserInstallationState(ctx, userId, intgName); delErr != nil {
			return "", fmt.Errorf("delete existing user install state: %w", delErr)
		}

		create := client.IntegrationUserInstallState.Create().
			SetUserID(userId).
			SetIntegrationName(intgName).
			SetOauthState(state).
			SetExpiresAt(time.Now().Add(setupStateLifetime))

		if createErr := create.Exec(ctx); createErr != nil {
			return "", createErr
		}
		return state, nil
	}
	return ent.WithTxReturning(ctx, s.db, createFreshStateFn)
}

func (s *IntegrationsService) updateUserInstallationStateWithOptions(ctx context.Context, id uuid.UUID, options []rez.IntegrationInstallationTarget) error {
	targets := map[string]json.RawMessage{}
	for _, opt := range options {
		if _, exists := targets[opt.DisplayName]; exists {
			return fmt.Errorf("multiple installation targets for display name %q", opt.DisplayName)
		}
		cfg, cfgErr := opt.Config.Encode()
		if cfgErr != nil {
			return fmt.Errorf("failed to encode integration option: %w", cfgErr)
		}
		targets[opt.DisplayName] = cfg
	}
	encodedTargets, encodeErr := json.Marshal(targets)
	if encodeErr != nil {
		return fmt.Errorf("encode installation targets: %w", encodeErr)
	}

	update := s.db.Client(ctx).IntegrationUserInstallState.UpdateOneID(id).
		SetInstallationTargetConfigs(encodedTargets).
		SetExpiresAt(time.Now().Add(setupStateLifetime))
	if updateErr := update.Exec(ctx); updateErr != nil {
		return fmt.Errorf("update installation state: %w", updateErr)
	}
	return nil
}

// claimUserInstallationState marks the user's unexpired setup state of the integration used by this callback, and
// returns it. A state that is unknown, expired or already claimed is refused.
func (s *IntegrationsService) claimUserInstallationState(ctx context.Context, userId uuid.UUID, intgName string, state string) (*ent.IntegrationUserInstallState, error) {
	now := time.Now()
	claim := s.db.Client(ctx).IntegrationUserInstallState.Update().
		Where(
			iuis.UserID(userId),
			iuis.IntegrationName(intgName),
			iuis.OauthState(state),
			iuis.ClaimedAtIsNil(),
			iuis.ExpiresAtGT(now),
		).
		SetClaimedAt(now)
	claimed, claimErr := claim.Save(ctx)
	if claimErr != nil {
		return nil, fmt.Errorf("claim installation state: %w", claimErr)
	}
	if claimed != 1 {
		return nil, errSetupStateInvalid
	}
	// A setup started since replaces the row with another state, so the claimed one is read by its state.
	claimedState := s.db.Client(ctx).IntegrationUserInstallState.Query().
		Where(
			iuis.UserID(userId),
			iuis.IntegrationName(intgName),
			iuis.OauthState(state),
			iuis.ClaimedAtNotNil(),
		)
	installState, queryErr := claimedState.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, errSetupStateInvalid
		}
		return nil, fmt.Errorf("query claimed installation state: %w", queryErr)
	}
	return installState, nil
}

// lookupClaimedUserInstallationState returns the user's claimed, unexpired setup state of the integration.
func (s *IntegrationsService) lookupClaimedUserInstallationState(ctx context.Context, userId uuid.UUID, intgName string) (*ent.IntegrationUserInstallState, error) {
	query := s.db.Client(ctx).IntegrationUserInstallState.Query().
		Where(
			iuis.UserID(userId),
			iuis.IntegrationName(intgName),
			iuis.ClaimedAtNotNil(),
			iuis.ExpiresAtGT(time.Now()),
		)
	state, queryErr := query.Only(ctx)
	if queryErr != nil {
		if ent.IsNotFound(queryErr) {
			return nil, errSetupStateInvalid
		}
		return nil, fmt.Errorf("query installation state: %w", queryErr)
	}
	return state, nil
}

// installFromUserInstallationState installs the targets and consumes the setup state in one transaction, so a
// setup state installs once and a failed install leaves it unconsumed.
func (s *IntegrationsService) installFromUserInstallationState(ctx context.Context, state *ent.IntegrationUserInstallState, targets []rez.IntegrationInstallationTarget) ([]rez.InstalledIntegration, error) {
	p, pErr := s.registry.Get(state.IntegrationName)
	if pErr != nil {
		return nil, fmt.Errorf("get integration package %s: %w", state.IntegrationName, pErr)
	}
	consume := func(ctx context.Context, tx *ent.Client) error {
		consumeState := tx.IntegrationUserInstallState.Delete().
			Where(iuis.ID(state.ID), iuis.ClaimedAtNotNil(), iuis.ExpiresAtGT(time.Now()))
		consumed, consumeErr := consumeState.Exec(ctx)
		if consumeErr != nil {
			return fmt.Errorf("consume installation state: %w", consumeErr)
		}
		if consumed != 1 {
			return errSetupStateInvalid
		}
		return nil
	}
	return s.installTargets(ctx, p, targets, consume)
}

// getOAuthIntegration returns the integration with a copy of its OAuth configuration redirecting to Rezible.
func (s *IntegrationsService) getOAuthIntegration(name string) (rez.OAuth2FlowIntegration, *oauth2.Config, error) {
	oi, oiErr := s.registry.GetOAuth2FlowIntegration(name)
	if oiErr != nil {
		return nil, nil, fmt.Errorf("invalid integration: %w", oiErr)
	}
	cfg := *oi.OAuth2Config()
	if redirectUrl := s.oauthRedirectUrlBase.JoinPath(name); redirectUrl != nil {
		cfg.RedirectURL = redirectUrl.String()
	}
	return oi, &cfg, nil
}

func (s *IntegrationsService) StartOAuth2Flow(ctx context.Context, integrationName string) (string, error) {
	userId, ok := execution.GetContext(ctx).UserID()
	if !ok {
		return "", errs.ErrAuthSessionMissing
	}
	// Requirements are checked when a new target is written, once the target is known: setting up an existing
	// installation again is always allowed.
	_, cfg, intgErr := s.getOAuthIntegration(integrationName)
	if intgErr != nil {
		return "", fmt.Errorf("failed to get integration: %w", intgErr)
	}
	state, stateErr := s.makeUserOAuthInstallationState(ctx, userId, integrationName)
	if stateErr != nil {
		return "", fmt.Errorf("failed to make oauth state: %w", stateErr)
	}
	return cfg.AuthCodeURL(state), nil
}

func (s *IntegrationsService) CompleteOAuth2Flow(ctx context.Context, integrationName string, params rez.CompleteIntegrationOAuth2FlowParams) (*rez.CompleteIntegrationOAuth2FlowResult, error) {
	if params.State == "" {
		return nil, errSetupStateInvalid
	}
	userId, ok := execution.GetContext(ctx).UserID()
	if !ok {
		return nil, errs.ErrAuthSessionMissing
	}

	oi, cfg, intgErr := s.getOAuthIntegration(integrationName)
	if intgErr != nil {
		return nil, fmt.Errorf("failed to get integration: %w", intgErr)
	}
	// The state is claimed before the code is exchanged, so a callback is completed at most once.
	installState, installStateErr := s.claimUserInstallationState(ctx, userId, integrationName, params.State)
	if installStateErr != nil {
		return nil, installStateErr
	}
	var opts []oauth2.AuthCodeOption
	if params.ClientVerifier != nil {
		opts = append(opts, oauth2.VerifierOption(*params.ClientVerifier))
	}
	token, tokenErr := cfg.Exchange(ctx, params.Code, opts...)
	if tokenErr != nil {
		return nil, fmt.Errorf("exchange token: %w", tokenErr)
	}
	options, optionsErr := oi.RetrieveInstallationTargetOptions(ctx, token)
	if optionsErr != nil {
		return nil, fmt.Errorf("retrieve installation targets: %w", optionsErr)
	}

	if len(options) == 0 {
		return nil, fmt.Errorf("no installation targets returned")
	}

	if len(options) == 1 {
		installed, installErr := s.installFromUserInstallationState(ctx, installState, options)
		if installErr != nil {
			return nil, fmt.Errorf("install single target options: %w", installErr)
		}
		return &rez.CompleteIntegrationOAuth2FlowResult{Installed: installed}, nil
	}

	updateErr := s.updateUserInstallationStateWithOptions(ctx, installState.ID, options)
	if updateErr != nil {
		return nil, fmt.Errorf("failed to update user installation state: %w", updateErr)
	}
	return &rez.CompleteIntegrationOAuth2FlowResult{
		InstallationTargetSelectionRequired: true,
		InstallationTargetOptions:           options,
	}, nil
}

func (s *IntegrationsService) decodeStateInstallationTargets(state *ent.IntegrationUserInstallState) ([]rez.IntegrationInstallationTarget, error) {
	var targetConfigs map[string]json.RawMessage
	if len(state.InstallationTargetConfigs) > 0 {
		if decodeErr := json.Unmarshal(state.InstallationTargetConfigs, &targetConfigs); decodeErr != nil {
			return nil, fmt.Errorf("decode installation targets: %w", decodeErr)
		}
	}
	oi, oiErr := s.registry.Lookup[rez.OAuth2FlowIntegration](state.IntegrationName)
	if oiErr != nil {
		return nil, fmt.Errorf("get integration: %w", oiErr)
	}
	targets := make([]rez.IntegrationInstallationTarget, 0, len(targetConfigs))
	for displayName, rawCfg := range targetConfigs {
		cfg, cfgErr := oi.DecodeInstallationConfig(rawCfg)
		if cfgErr != nil {
			return nil, fmt.Errorf("invalid installation config: %w", cfgErr)
		}
		targets = append(targets, rez.IntegrationInstallationTarget{
			DisplayName: displayName,
			Config:      cfg,
		})
	}
	return targets, nil
}

func (s *IntegrationsService) ListUserInstallationTargets(ctx context.Context) ([]rez.IntegrationInstallationTarget, error) {
	userId, ok := execution.GetContext(ctx).UserID()
	if !ok {
		return nil, errs.ErrAuthSessionMissing
	}
	query := s.db.Client(ctx).IntegrationUserInstallState.Query().
		Where(
			iuis.UserID(userId),
			iuis.InstallationTargetConfigsNotNil(),
			iuis.ClaimedAtNotNil(),
			iuis.ExpiresAtGT(time.Now()),
		)
	states, queryErr := query.All(ctx)
	if queryErr != nil {
		if !ent.IsNotFound(queryErr) {
			return nil, fmt.Errorf("query failed: %w", queryErr)
		}
	}
	targets := make([]rez.IntegrationInstallationTarget, 0, len(states))
	for _, state := range states {
		stateTargets, targetErr := s.decodeStateInstallationTargets(state)
		if targetErr != nil {
			return nil, fmt.Errorf("failed to decode installation targets: %w", targetErr)
		}
		targets = append(targets, stateTargets...)
	}
	return targets, nil
}

func (s *IntegrationsService) InstallFromUserInstallationTargets(ctx context.Context, intgName string, resourceRefs []string) ([]rez.InstalledIntegration, error) {
	userId, ok := execution.GetContext(ctx).UserID()
	if !ok {
		return nil, errs.ErrAuthSessionMissing
	}
	state, stateErr := s.lookupClaimedUserInstallationState(ctx, userId, intgName)
	if stateErr != nil {
		return nil, stateErr
	}
	options, decodeErr := s.decodeStateInstallationTargets(state)
	if decodeErr != nil {
		return nil, fmt.Errorf("decode installation targets: %w", decodeErr)
	}

	offered := make(map[string]rez.IntegrationInstallationTarget, len(options))
	for _, option := range options {
		offered[option.Config.InstallationTargetRef().ResourceRef] = option
	}
	// Every requested target must be offered before any is installed, and each is installed once.
	requested := mapset.NewSet[string]()
	selected := make([]rez.IntegrationInstallationTarget, 0, len(resourceRefs))
	for _, ref := range resourceRefs {
		if !requested.Add(ref) {
			continue
		}
		option, isOffered := offered[ref]
		if !isOffered {
			return nil, errs.New(errs.CodeInvalidInput, "A selected target is not one of this setup's options.")
		}
		selected = append(selected, option)
	}
	if len(selected) == 0 {
		return nil, errs.New(errs.CodeInvalidInput, "Select at least one target to connect.")
	}
	installed, installErr := s.installFromUserInstallationState(ctx, state, selected)
	if installErr != nil {
		return nil, fmt.Errorf("failed to install targets: %w", installErr)
	}
	return installed, nil
}

func (s *IntegrationsService) RequestIntegrationEventSync(ctx context.Context, id uuid.UUID, sources []string) error {
	args := jobs.SyncIntegrationSourceEvents{
		SyncReason:    "manual",
		IntegrationId: id,
		Sources:       sources,
	}
	opts := &river.InsertOpts{
		UniqueOpts: river.UniqueOpts{
			ByArgs:  true,
			ByState: jobs.UniqueStateNonCompleted,
		},
	}
	_, insertErr := s.jobs.Insert(ctx, args, opts)
	return insertErr
}

func (s *IntegrationsService) JobWorkers() []jobs.WorkerDefinition {
	return []jobs.WorkerDefinition{
		jobs.DefineWorkerFunc(s.syncScheduledIntegrationSources),
	}
}

// syncScheduledIntegrationSources queues a sync of the scheduled sources of every installation whose integration
// declares them, each under its own tenant. It runs as the system, since installations span organizations.
func (s *IntegrationsService) syncScheduledIntegrationSources(ctx context.Context, _ jobs.SyncScheduledIntegrationSources) error {
	installations, listErr := s.ListInstallations(ctx)
	if listErr != nil {
		return fmt.Errorf("list installations: %w", listErr)
	}
	var insertErrs []error
	for _, installation := range installations {
		scheduled, lookupErr := s.registry.Lookup[integrations.IntegrationWithScheduledSync](installation.Name)
		if lookupErr != nil {
			// Integrations without scheduled sources, or no longer available, are skipped.
			continue
		}
		sources := scheduled.ScheduledSyncSources()
		if len(sources) == 0 {
			continue
		}
		tenantCtx := execution.NewTenantContext(ctx, installation.TenantID)
		args := jobs.SyncIntegrationSourceEvents{
			IntegrationId: installation.ID,
			Sources:       sources,
			SyncReason:    "scheduled",
		}
		opts := &river.InsertOpts{
			UniqueOpts: river.UniqueOpts{
				ByArgs:  true,
				ByState: jobs.UniqueStateNonCompleted,
			},
		}
		if _, insertErr := s.jobs.Insert(tenantCtx, args, opts); insertErr != nil {
			insertErrs = append(insertErrs, fmt.Errorf("queue scheduled sync for %s: %w", installation.ID, insertErr))
		}
	}
	return errors.Join(insertErrs...)
}

func (s *IntegrationsService) ListIntegrationEventSyncRuns(ctx context.Context, id uuid.UUID) ([]*ent.IntegrationEventSyncRun, error) {
	return s.db.Client(ctx).IntegrationEventSyncRun.Query().
		Where(iesr.IntegrationID(id)).
		Order(iesr.ByStartedAt(sql.OrderDesc()), iesr.ByID(sql.OrderDesc())).
		Limit(5).
		All(ctx)
}
