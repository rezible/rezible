package integrations

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/firebase/genkit/go/ai"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"
)

var (
	ErrUnknownIntegration     = fmt.Errorf("%w: unknown integration", errs.ErrNotFound)
	ErrCapabilityNotSupported = fmt.Errorf("%w: integration capability not supported", errs.ErrUnprocessableInput)
	// ErrAuthorizationEnded is returned for a grant reference whose installation has been deleted or set up
	// again. Work bound to it stops without retrying.
	ErrAuthorizationEnded = fmt.Errorf("%w: integration installation authorization ended", errs.ErrConflict)
)

type (
	IntegrationInstallState struct {
		Installed   []rez.InstalledIntegration
		Preferences *ent.OrganizationPreferences
		// Target is the new installation's target, or nil when it isn't known yet.
		Target *rez.ProviderResourceRef
	}

	// IntegrationWithInstallRequirements is implemented by integrations that can only be newly installed in some tenant states.
	// Existing installations can always be updated or removed.
	IntegrationWithInstallRequirements interface {
		CheckInstallRequirements(*IntegrationInstallState) error
	}

	// IntegrationWithExclusiveTarget is implemented by integrations whose provider target can be installed by at
	// most one tenant at a time.
	IntegrationWithExclusiveTarget interface {
		InstallsExclusiveTarget()
	}

	// IntegrationWithManualInstall is implemented by integrations an admin can install from supplied
	// configuration. NewInstallationConfig validates that input for a new installation, and is the only operation
	// that may allocate a local target reference.
	IntegrationWithManualInstall interface {
		NewInstallationConfig(raw []byte) (rez.IntegrationInstallationConfig, error)
	}

	IntegrationWithWebhookHandler interface {
		WebhookHandler() http.Handler
	}

	// IntegrationWithEventDelivery is implemented by integrations whose installations send Rezible events as
	// they happen, such as by webhook.
	IntegrationWithEventDelivery interface {
		DeliversProviderEvents()
	}

	IntegrationWithProviderEventQuerier interface {
		MakeProviderEventQuerier(*ent.Integration) (rez.ProviderEventQuerier, error)
	}

	IntegrationWithAgentToolProvider interface {
		GetAvailableAgentTools(context.Context, []rez.InstalledIntegration, rez.GetAvailableAiAgentToolsParams) ([]ai.Tool, error)
	}

	// IntegrationWithScheduledSync is implemented by integrations whose sources are synced hourly, as well as
	// when an installation is saved.
	IntegrationWithScheduledSync interface {
		ScheduledSyncSources() []string
	}

	// InstalledIntegrationWithMetadata exposes read-only facts about an installation. They are returned to anyone
	// who can see the installation, so they must never be secret.
	InstalledIntegrationWithMetadata interface {
		Metadata() map[string]string
	}
)

// ValidateResourceRef checks the ref names a provider and resource, and a namespace for any provider but rezible.
func ValidateResourceRef(ref rez.ProviderResourceRef) error {
	if strings.TrimSpace(ref.Provider) == "" {
		return fmt.Errorf("provider is required")
	}
	if strings.TrimSpace(ref.ResourceRef) == "" {
		return fmt.Errorf("resource_ref is required")
	}
	if ref.Provider != "rezible" && strings.TrimSpace(ref.ProviderNamespace) == "" {
		return fmt.Errorf("provider_namespace is required for provider %q", ref.Provider)
	}
	return nil
}

// SourceCursor returns the cursor to query the event source from, and whether to query it: a source with a
// cursor, or every source when there are no cursors.
func SourceCursor(cursors rez.ProviderEventSourceCursors, source string) (string, bool) {
	cursor, ok := cursors[source]
	return cursor, ok || len(cursors) == 0
}

// As returns the installed integration as capability T, or ErrCapabilityNotSupported.
func As[T any](ii rez.InstalledIntegration) (T, error) {
	capability, supported := ii.(T)
	if !supported {
		return capability, fmt.Errorf("%w: %s does not implement %s", ErrCapabilityNotSupported, ii.Integration().Name, reflect.TypeFor[T]())
	}
	return capability, nil
}

// LookupInstallationAs returns the installation as capability T.
// It returns errs.ErrNotFound or ErrCapabilityNotSupported.
func LookupInstallationAs[T any](ctx context.Context, getter rez.InstalledIntegrationGetter, id uuid.UUID) (T, error) {
	ii, getErr := getter.GetInstalledIntegration(ctx, id)
	if getErr != nil {
		var zero T
		return zero, getErr
	}
	return As[T](ii)
}

// GrantRef is the installation and authorization that queued provider work runs under.
type GrantRef struct {
	IntegrationID   uuid.UUID `json:"integration_id"`
	AuthorizationID uuid.UUID `json:"authorization_id"`
}

// CheckSavedTarget checks that the configuration decoded from a saved installation names the installation's own
// target, for integrations whose configuration encodes its target identity.
func CheckSavedTarget(intg *ent.Integration, cfg rez.IntegrationInstallationConfig) error {
	ref := cfg.InstallationTargetRef()
	if ref.Provider != intg.Provider || ref.ProviderNamespace != intg.Name || ref.ResourceRef != intg.ProviderInstallationRef {
		return fmt.Errorf("installation %s config names another target", intg.ID)
	}
	return nil
}

// GrantRefOf is the installation's current grant reference.
func GrantRefOf(intg *ent.Integration) GrantRef {
	return GrantRef{IntegrationID: intg.ID, AuthorizationID: intg.AuthorizationID}
}

// ResolveGrant returns the installation while it still holds the referenced authorization. It returns
// ErrAuthorizationEnded once the installation is deleted or set up again, and any other lookup failure as is, so
// the caller can retry.
func ResolveGrant(ctx context.Context, lookup rez.IntegrationInstallationLookup, ref GrantRef) (*ent.Integration, error) {
	if ref.IntegrationID == uuid.Nil || ref.AuthorizationID == uuid.Nil {
		return nil, fmt.Errorf("%w: incomplete grant reference", errs.ErrInvalidInput)
	}
	params := rez.LookupInstallationParams{ID: ref.IntegrationID, AuthorizationID: ref.AuthorizationID}
	intg, lookupErr := lookup.LookupInstallation(ctx, params)
	if lookupErr != nil {
		if ent.IsNotFound(lookupErr) {
			return nil, ErrAuthorizationEnded
		}
		return nil, fmt.Errorf("lookup installation: %w", lookupErr)
	}
	return intg, nil
}

// LookupRepositoryReader returns the oldest installation that reads a repository with one of the aliases, with
// that alias, or nil when none does.
func LookupRepositoryReader(ctx context.Context, getter rez.InstalledIntegrationGetter, aliases []rez.ProviderResourceRef) (RepositoryReader, *rez.ProviderResourceRef, error) {
	return lookupRepositoryInstallation(ctx, getter, aliases, RepositoryReader.ReadsRepository)
}

// lookupRepositoryInstallation returns the oldest installation with capability T that supports a repository with
// one of the aliases, with that alias.
func lookupRepositoryInstallation[T any](ctx context.Context, getter rez.InstalledIntegrationGetter, aliases []rez.ProviderResourceRef, supports func(T, rez.ProviderResourceRef) bool) (T, *rez.ProviderResourceRef, error) {
	var none T
	installed, listErr := getter.ListAllInstalled(ctx)
	if listErr != nil {
		return none, nil, fmt.Errorf("list installed integrations: %w", listErr)
	}
	slices.SortFunc(installed, func(a, b rez.InstalledIntegration) int {
		if order := a.Integration().CreatedAt.Compare(b.Integration().CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(a.Integration().ID.String(), b.Integration().ID.String())
	})
	for _, ii := range installed {
		capability, supported := ii.(T)
		if !supported {
			continue
		}
		for _, alias := range aliases {
			if supports(capability, alias) {
				return capability, &alias, nil
			}
		}
	}
	return none, nil, nil
}

// DirectMessageSenders are the installations that can send members direct messages.
type DirectMessageSenders struct {
	Senders []DirectMessageSender
	// Unresolved holds the errors of installations that could not be resolved, any of which might send.
	Unresolved []error
}

// ListDirectMessageSenders returns the installations that can send direct messages, in installation order.
// An installation of an integration that is no longer registered is skipped.
func ListDirectMessageSenders(ctx context.Context, installations rez.IntegrationService) (*DirectMessageSenders, error) {
	installed, listErr := installations.ListInstallations(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list installations: %w", listErr)
	}
	senders := &DirectMessageSenders{}
	for _, installation := range installed {
		ii, resolveErr := installations.AsInstalledIntegration(installation)
		if errors.Is(resolveErr, ErrUnknownIntegration) {
			continue
		}
		if resolveErr != nil {
			senders.Unresolved = append(senders.Unresolved, resolveErr)
			continue
		}
		if sender, supported := ii.(DirectMessageSender); supported {
			senders.Senders = append(senders.Senders, sender)
		}
	}
	return senders, nil
}

// Description says how members are sent direct messages, as the first sender describes it. It is empty when
// there is no sender. known is false when there is no sender but an unresolved installation might be one.
func (s *DirectMessageSenders) Description() (description string, known bool) {
	if len(s.Senders) > 0 {
		return s.Senders[0].DirectMessageDescription(), true
	}
	return "", len(s.Unresolved) == 0
}

const (
	// CapabilityDeployments is what an installation that reports deployments, such as a webhook with the
	// deployment preset, says it provides.
	CapabilityDeployments = "deployments"
	// CapabilityCodeChanges is what an installation that reports merged code changes, such as a code forge,
	// says it provides.
	CapabilityCodeChanges = "code_changes"
	// CapabilityEnvironments is what an installation whose events report the environment they happened in
	// says it provides. Its reported values map to the organization's environments.
	CapabilityEnvironments = "environments"
	// CapabilityLogs is reported by an installation configured to read logs (LogQuerier).
	CapabilityLogs = "logs"
	// CapabilityMetrics is reported by an installation configured to read metrics (MetricQuerier).
	CapabilityMetrics = "metrics"
	// CapabilityWatchMetrics is reported by an installation configured to read watch metrics
	// (WatchMetricReader).
	CapabilityWatchMetrics = "watch_metrics"
	// CapabilityRepositories is reported by an installation configured to read repositories
	// (RepositoryReader).
	CapabilityRepositories = "repositories"
)

// ConfiguredCapabilities returns the capabilities of the readers the installation implements and is configured
// to use, in a fixed order. An installation's Capabilities returns its static capabilities followed by these.
// Every check is local: none calls a provider.
func ConfiguredCapabilities(ii rez.InstalledIntegration) []string {
	var configured []string
	if reader, supported := ii.(LogQuerier); supported && reader.CheckLogsAvailable() == nil {
		configured = append(configured, CapabilityLogs)
	}
	if reader, supported := ii.(MetricQuerier); supported && reader.CheckMetricsAvailable() == nil {
		configured = append(configured, CapabilityMetrics)
	}
	if reader, supported := ii.(WatchMetricReader); supported {
		if datasource, datasourceErr := reader.WatchDatasource(); datasourceErr == nil && datasource != "" {
			configured = append(configured, CapabilityWatchMetrics)
		}
	}
	if reader, supported := ii.(RepositoryReader); supported && reader.CheckRepositoriesAvailable() == nil {
		configured = append(configured, CapabilityRepositories)
	}
	return configured
}

// mightProvide reports whether a failed installation's definition lists the capability, so the installation
// might have provided it.
func mightProvide(resolution rez.InstallationResolution, capability string) bool {
	return resolution.Err != nil && slices.Contains(resolution.Definition.Capabilities(), capability)
}

// capabilityNoun names a capability in a reason.
func capabilityNoun(capability string) string {
	return strings.ReplaceAll(capability, "_", " ")
}

// ReportedFeature says whether an installation reports the capability, such as deployments. One installation
// that reports it settles that it is available, whatever else failed to load.
func ReportedFeature(resolved []rez.InstallationResolution, capability string) rezai.SourceAvailability {
	failed := false
	for _, resolution := range resolved {
		if resolution.Err == nil && slices.Contains(resolution.Installation.Capabilities(), capability) {
			return rezai.AvailableSource()
		}
		failed = failed || mightProvide(resolution, capability)
	}
	if failed {
		return rezai.UnknownSource(fmt.Sprintf("an installation that might report %s could not be loaded", capabilityNoun(capability)))
	}
	return rezai.UnavailableSource(fmt.Sprintf("no %s integration installed", capabilityNoun(capability)))
}

// Sources says which sources the organization's installations can read, and why not.
type Sources struct {
	Logs    rezai.SourceAvailability
	Metrics rezai.SourceAvailability
	Changes rezai.SourceAvailability
	// CodeChanges is whether merged code changes are reported, so deployments can be linked to them.
	CodeChanges rezai.SourceAvailability
}

// checkSources says which sources the resolved installations can read, and why not.
func checkSources(resolved []rez.InstallationResolution) Sources {
	_, logs := LogSources(resolved)
	_, metrics := MetricSources(resolved)
	return Sources{
		Logs:        logs,
		Metrics:     metrics,
		Changes:     ReportedFeature(resolved, CapabilityDeployments),
		CodeChanges: ReportedFeature(resolved, CapabilityCodeChanges),
	}
}

// LoadSources resolves the installations and says which sources they can read. When the installations cannot
// be loaded at all, every source is unknown.
func LoadSources(ctx context.Context, getter rez.InstalledIntegrationGetter) Sources {
	resolved, resolveErr := getter.ResolveInstalled(ctx)
	if resolveErr != nil {
		slog.ErrorContext(ctx, "resolve installed integrations for sources", "error", resolveErr)
		unknown := rezai.UnknownSource("installed integrations could not be loaded")
		return Sources{Logs: unknown, Metrics: unknown, Changes: unknown, CodeChanges: unknown}
	}
	return checkSources(resolved)
}

// configuredSources returns the installations configured to read a source, in resolution order, each made
// into a source S from its reader T, and whether the source can be read. An installation that failed to load and
// might read it leaves that unknown. With no reader, the oldest installation's own reason is kept, or else
// noneInstalled.
func configuredSources[T, S any](resolved []rez.InstallationResolution, capability string, check func(T) error, source func(*ent.Integration, T) S, noneInstalled string) ([]S, rezai.SourceAvailability) {
	var sources []S
	failed := false
	reason := noneInstalled
	unconfigured := false
	for _, resolution := range resolved {
		if resolution.Err != nil {
			failed = failed || mightProvide(resolution, capability)
			continue
		}
		reader, supported := resolution.Installation.(T)
		if !supported {
			continue
		}
		if checkErr := check(reader); checkErr != nil {
			if !unconfigured {
				reason, unconfigured = checkErr.Error(), true
			}
			continue
		}
		sources = append(sources, source(resolution.Installation.Integration(), reader))
	}
	switch {
	case failed:
		return sources, rezai.UnknownSource(fmt.Sprintf("an installation that might read %s could not be loaded", capabilityNoun(capability)))
	case len(sources) > 0:
		return sources, rezai.AvailableSource()
	}
	return nil, rezai.UnavailableSource(reason)
}

// LogSource is an installation configured to read logs.
type LogSource struct {
	Installation *ent.Integration
	Querier      LogQuerier
}

// LogSources returns the installations configured to read logs, oldest first, and whether logs can be read.
func LogSources(resolved []rez.InstallationResolution) ([]*LogSource, rezai.SourceAvailability) {
	source := func(installation *ent.Integration, querier LogQuerier) *LogSource {
		return &LogSource{Installation: installation, Querier: querier}
	}
	return configuredSources(resolved, CapabilityLogs, LogQuerier.CheckLogsAvailable, source, "no logs integration installed")
}

// MetricSource is an installation configured to read metrics.
type MetricSource struct {
	Installation *ent.Integration
	Querier      MetricQuerier
}

// MetricSources returns the installations configured to read metrics, oldest first, and whether metrics can be
// read.
func MetricSources(resolved []rez.InstallationResolution) ([]*MetricSource, rezai.SourceAvailability) {
	source := func(installation *ent.Integration, querier MetricQuerier) *MetricSource {
		return &MetricSource{Installation: installation, Querier: querier}
	}
	return configuredSources(resolved, CapabilityMetrics, MetricQuerier.CheckMetricsAvailable, source, "no metrics source is connected")
}

var (
	// ErrSeveralLogSources is more than one log source that could read the service.
	ErrSeveralLogSources = errors.New("several log sources could read the service")
	// ErrNoAlertingRule is no metrics source reporting the alerting rule.
	ErrNoAlertingRule = errors.New("no metrics source reports the alerting rule")
	// ErrSeveralAlertingRuleSources is more than one metrics source reporting the alerting rule.
	ErrSeveralAlertingRuleSources = errors.New("several metrics sources report the alerting rule")
	// ErrSelectionIncomplete is a source selection that a lookup that failed or was cut short could change.
	ErrSelectionIncomplete = errors.New("a lookup that could change the source failed")
)

// LogCandidate is an installation configured to read logs, with the service's aliases from it.
type LogCandidate struct {
	Source  *LogSource
	Aliases []string
	// Incomplete is set when the aliases could not all be loaded.
	Incomplete bool
}

// LogSelection is the source chosen to read a service's logs, and the service's identity for that source.
type LogSelection struct {
	Source  *LogSource
	Service LogService
}

// SelectLogSource chooses the source of a service's logs from the configured log readers. The one candidate
// with an alias its reader uses wins. With none, the display name is used only when there is one candidate.
// Several matches, counting a usable alias among an incomplete candidate's loaded aliases, or several
// candidates with no match, are ErrSeveralLogSources. Otherwise a candidate whose aliases could not all be
// loaded is ErrSelectionIncomplete, since its missing aliases could change the choice.
func SelectLogSource(candidates []LogCandidate, displayName string) (*LogSelection, error) {
	if len(candidates) == 0 {
		return nil, errors.New("no log source to select from")
	}
	var matches []*LogSelection
	incomplete := false
	for _, candidate := range candidates {
		incomplete = incomplete || candidate.Incomplete
		service := LogService{DisplayName: displayName, Aliases: candidate.Aliases}
		if candidate.Source.Querier.LogServiceName(service).FromAlias {
			matches = append(matches, &LogSelection{Source: candidate.Source, Service: service})
		}
	}
	switch {
	case len(matches) > 1:
		return nil, ErrSeveralLogSources
	case incomplete:
		return nil, ErrSelectionIncomplete
	case len(matches) == 1:
		return matches[0], nil
	case len(candidates) == 1:
		service := LogService{DisplayName: displayName, Aliases: candidates[0].Aliases}
		return &LogSelection{Source: candidates[0].Source, Service: service}, nil
	}
	return nil, ErrSeveralLogSources
}

// AlertingRuleCandidate is an installation configured to read metrics, with its rules for an alert name.
type AlertingRuleCandidate struct {
	Source *MetricSource
	Rules  []AlertingRule
	// LookupFailed is set when its rules could not be listed.
	LookupFailed bool
}

// SelectAlertingRuleSource chooses the one metrics source reporting a rule with the alert name and exactly the
// expression. Several matching rules on one source count once. It returns ErrNoAlertingRule when none reports
// one, ErrSeveralAlertingRuleSources when more than one does, and ErrSelectionIncomplete when a failed lookup
// could change the choice.
func SelectAlertingRuleSource(candidates []AlertingRuleCandidate, alertName, expression string) (*MetricSource, error) {
	var matches []*MetricSource
	failed := false
	for _, candidate := range candidates {
		if candidate.LookupFailed {
			failed = true
			continue
		}
		if slices.ContainsFunc(candidate.Rules, func(rule AlertingRule) bool { return rule.Name == alertName && rule.Query == expression }) {
			matches = append(matches, candidate.Source)
		}
	}
	switch {
	case len(matches) > 1:
		return nil, ErrSeveralAlertingRuleSources
	case failed:
		return nil, ErrSelectionIncomplete
	case len(matches) == 1:
		return matches[0], nil
	}
	return nil, ErrNoAlertingRule
}

const webhookTokenBytes = 32

// NewWebhookToken returns a random URL-safe token for an installation's webhook URL and the hash stored for it.
// The token itself is never stored.
func NewWebhookToken() (string, []byte, error) {
	raw := make([]byte, webhookTokenBytes)
	if _, readErr := rand.Read(raw); readErr != nil {
		return "", nil, fmt.Errorf("read random token: %w", readErr)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, WebhookTokenHash(token), nil
}

// WebhookTokenHash is the stored form of a webhook URL token.
func WebhookTokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// ReceivesEvents reports whether an integration's installations send Rezible events, as they happen or by sync.
func ReceivesEvents(definition rez.IntegrationDefinition) bool {
	_, delivers := definition.(IntegrationWithEventDelivery)
	_, syncs := definition.(IntegrationWithProviderEventQuerier)
	return delivers || syncs
}

// SettingsSource is where user settings being decoded came from, which decides how unknown keys are treated.
type SettingsSource int

const (
	// SubmittedSettings are settings a person submits: unknown keys are invalid input.
	SubmittedSettings SettingsSource = iota
	// StoredSettings are an installation's stored settings: unknown keys are ignored, so a release reads
	// settings that a newer release, running beside it during a deploy, has written.
	StoredSettings
)

// DecodeUserSettings decodes user settings by the json tags of T. Mistyped values are invalid input, and
// missing settings decode to the zero value.
func DecodeUserSettings[T any](userSettings []byte, source SettingsSource) (*T, error) {
	var settings T
	if len(userSettings) == 0 {
		return &settings, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(userSettings))
	if source == SubmittedSettings {
		decoder.DisallowUnknownFields()
	}
	if decodeErr := decoder.Decode(&settings); decodeErr != nil {
		return nil, fmt.Errorf("%w: invalid settings: %w", errs.ErrInvalidInput, decodeErr)
	}
	return &settings, nil
}
