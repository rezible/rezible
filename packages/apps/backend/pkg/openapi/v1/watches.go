package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/watches"
)

type WatchesHandler interface {
	ListAutoWatchDefinitions(context.Context, *ListAutoWatchDefinitionsRequest) (*ListAutoWatchDefinitionsResponse, error)
	CreateAutoWatchDefinition(context.Context, *CreateAutoWatchDefinitionRequest) (*CreateAutoWatchDefinitionResponse, error)
	UpdateAutoWatchDefinition(context.Context, *UpdateAutoWatchDefinitionRequest) (*UpdateAutoWatchDefinitionResponse, error)
	VerifyAutoWatchDefinition(context.Context, *VerifyAutoWatchDefinitionRequest) (*VerifyAutoWatchDefinitionResponse, error)
	SetAutoWatchDefinitionMode(context.Context, *SetAutoWatchDefinitionModeRequest) (*SetAutoWatchDefinitionModeResponse, error)
	SetAutoWatchDefinitionEnabled(context.Context, *SetAutoWatchDefinitionEnabledRequest) (*SetAutoWatchDefinitionEnabledResponse, error)

	ListWatches(context.Context, *ListWatchesRequest) (*ListWatchesResponse, error)
	GetWatch(context.Context, *GetWatchRequest) (*GetWatchResponse, error)
}

func (o operations) RegisterWatches(api huma.API) {
	huma.Register(api, ListAutoWatchDefinitions, o.ListAutoWatchDefinitions)
	huma.Register(api, CreateAutoWatchDefinition, o.CreateAutoWatchDefinition)
	huma.Register(api, UpdateAutoWatchDefinition, o.UpdateAutoWatchDefinition)
	huma.Register(api, VerifyAutoWatchDefinition, o.VerifyAutoWatchDefinition)
	huma.Register(api, SetAutoWatchDefinitionMode, o.SetAutoWatchDefinitionMode)
	huma.Register(api, SetAutoWatchDefinitionEnabled, o.SetAutoWatchDefinitionEnabled)

	huma.Register(api, ListWatches, o.ListWatches)
	huma.Register(api, GetWatch, o.GetWatch)
}

type (
	AutoWatchDefinition struct {
		Id         uuid.UUID                     `json:"id"`
		Attributes AutoWatchDefinitionAttributes `json:"attributes"`
	}

	AutoWatchDefinitionAttributes struct {
		Title           string                 `json:"title"`
		Reasoning       string                 `json:"reasoning" doc:"Why the definition exists; empty when none was given"`
		Scope           WatchScope             `json:"scope"`
		Mode            string                 `json:"mode" enum:"shadow,notices_enabled"`
		Check           WatchCheckConfig       `json:"check" doc:"What the definition's watches check"`
		Verification    *AutoWatchVerification `json:"verification,omitempty" doc:"The latest check of the current definition; absent until it is checked"`
		VerifiedAt      *time.Time             `json:"verifiedAt,omitempty" doc:"When the current definition passed; absent while the definition creates no watches"`
		DisabledAt      *time.Time             `json:"disabledAt,omitempty" doc:"When the definition stopped: an admin disabled it or its scope's environment was archived"`
		ReadEligibility string                 `json:"readEligibility" enum:"eligible,not_verified,installation_unavailable,integration_removed,stale_datasource" doc:"Whether the definition's watches may read now: a verification holds only for the datasource it was made against"`
	}

	WatchScope struct {
		EnvironmentId *uuid.UUID `json:"environmentId,omitempty" doc:"The environment, when the scope is limited to one"`
		EntityId      *uuid.UUID `json:"entityId,omitempty" doc:"The entity, when the scope is limited to one"`
	}

	WatchCheckConfig struct {
		Kind         string                  `json:"kind" enum:"provider_read"`
		ProviderRead *WatchProviderReadCheck `json:"providerRead,omitempty" doc:"Set for a provider_read check"`
	}

	WatchProviderReadCheck struct {
		IntegrationId   uuid.UUID            `json:"integrationId" doc:"A metrics installation that reads watch metrics"`
		Read            string               `json:"read" enum:"error_ratio"`
		ErrorRatio      *WatchErrorRatioRead `json:"errorRatio,omitempty" doc:"Set for an error_ratio read"`
		Thresholds      *WatchThresholds     `json:"thresholds,omitempty" doc:"How the read is judged. A watch always has them; a definition may not. Ignored in requests."`
		Datasource      string               `json:"datasource,omitempty" doc:"The datasource a watch reads, resolved when it was created. Ignored in requests."`
		ReadEligibility string               `json:"readEligibility,omitempty" enum:"eligible,not_verified,installation_unavailable,integration_removed,stale_datasource" doc:"Whether a watch could read when it was created; a watch that could not reads nothing. Ignored in requests."`
	}

	WatchErrorRatioRead struct {
		RequestMetric   string                  `json:"requestMetric" doc:"A counter of handled requests"`
		ServiceMatchers []AutoWatchLabelMatcher `json:"serviceMatchers" doc:"Select the service in the environment" minItems:"1" maxItems:"8"`
		ErrorKind       string                  `json:"errorKind" enum:"label_match,separate_counter"`
		ErrorMatchers   []AutoWatchLabelMatcher `json:"errorMatchers" doc:"For label_match: select the errors among the requests" maxItems:"4"`
		ErrorMetric     string                  `json:"errorMetric" doc:"For separate_counter: a counter of errors read with the service matchers"`
	}

	AutoWatchLabelMatcher struct {
		Label string `json:"label"`
		Op    string `json:"op" enum:"eq,regex"`
		Value string `json:"value"`
	}

	AutoWatchVerification struct {
		CheckedAt     time.Time `json:"checkedAt"`
		Verified      bool      `json:"verified"`
		Failure       string    `json:"failure,omitempty" enum:"no_request_series,error_label_absent,unknown_error_metric,invalid_samples,read_failed"`
		FailureDetail string    `json:"failureDetail,omitempty" doc:"The absent error labels, the unknown metric, or for read_failed one of timeout, response_too_large, provider_rejected, provider_unavailable"`
		SeriesCount   int       `json:"seriesCount" doc:"Request series the definition matched in the last hour"`
		Requests      float64   `json:"requests" doc:"Requests in the last hour"`
		Errors        float64   `json:"errors" doc:"Errors in the last hour"`
		ErrorRate     *float64  `json:"errorRate,omitempty" doc:"Errors over requests in the last hour; absent with no requests"`
	}

	AutoWatchReadEstimate struct {
		PerDeployment     int `json:"perDeployment" doc:"Reads per deployment with no rollout time: the baseline hour and the evaluation hour"`
		PerRolloutBucket  int `json:"perRolloutBucket" doc:"Reads added per bucket of rollout between start and finish"`
		PerRecoveryBucket int `json:"perRecoveryBucket" doc:"Reads per bucket of recovery while a finding stays active"`
		BucketMinutes     int `json:"bucketMinutes"`
	}
)

func AutoWatchDefinitionFromEnt(config *ent.AutoWatchDefinition, eligibility rez.WatchReadEligibility) AutoWatchDefinition {
	attributes := AutoWatchDefinitionAttributes{
		ReadEligibility: string(eligibility),
		Title:           config.Title,
		Reasoning:       config.Reasoning,
		Mode:            config.Mode.String(),
		Check:           watchCheckConfigFromEnt(config.Check),
		VerifiedAt:      config.VerifiedAt,
		DisabledAt:      config.DisabledAt,
	}
	attributes.Scope = WatchScope{EnvironmentId: config.EnvironmentID, EntityId: config.KnowledgeEntityID}
	if config.Verification.CheckedAt != (time.Time{}) {
		attributes.Verification = autoWatchVerificationFromEnt(config.Verification)
	}
	return AutoWatchDefinition{Id: config.ID, Attributes: attributes}
}

func watchCheckConfigFromEnt(check schematypes.WatchCheckConfig) WatchCheckConfig {
	converted := WatchCheckConfig{Kind: string(check.Kind)}
	read := check.ProviderRead
	if read == nil {
		return converted
	}
	converted.ProviderRead = &WatchProviderReadCheck{
		IntegrationId:   read.IntegrationID,
		Read:            string(read.Read),
		Datasource:      read.Datasource,
		ReadEligibility: read.ReadEligibility,
	}
	if ratio := read.ErrorRatio; ratio != nil {
		errorRatio := errorRatioReadFromEnt(*ratio)
		converted.ProviderRead.ErrorRatio = &errorRatio
	}
	if thresholds := read.Thresholds; thresholds != nil {
		converted.ProviderRead.Thresholds = &WatchThresholds{
			BucketMinutes:             thresholds.BucketMinutes,
			BaselineMinutes:           thresholds.BaselineMinutes,
			EvaluationMinutes:         thresholds.EvaluationMinutes,
			ProvisionalRolloutMinutes: thresholds.ProvisionalRolloutMinutes,
			IngestionDelaySeconds:     thresholds.IngestionDelaySeconds,
			MinBaselineRequests:       thresholds.MinBaselineRequests,
			MinBucketRequests:         thresholds.MinBucketRequests,
			MinBucketErrors:           thresholds.MinBucketErrors,
			MinRateIncrease:           thresholds.MinRateIncrease,
			MinRateRatio:              thresholds.MinRateRatio,
			ConfirmationBuckets:       thresholds.ConfirmationBuckets,
			RecoveryRateRatio:         thresholds.RecoveryRateRatio,
			RecoveryRateIncrease:      thresholds.RecoveryRateIncrease,
			RecoveryBuckets:           thresholds.RecoveryBuckets,
			RecoveryCapMinutes:        thresholds.RecoveryCapMinutes,
			MaxReads:                  thresholds.MaxReads,
		}
	}
	return converted
}

func autoWatchMatcherFromEnt(matcher schematypes.WatchLabelMatcher) AutoWatchLabelMatcher {
	return AutoWatchLabelMatcher{Label: matcher.Label, Op: string(matcher.Op), Value: matcher.Value}
}

func autoWatchVerificationFromEnt(verification schematypes.WatchVerification) *AutoWatchVerification {
	converted := &AutoWatchVerification{
		CheckedAt:     verification.CheckedAt,
		Verified:      verification.Verified(),
		Failure:       string(verification.Failure),
		FailureDetail: verification.FailureDetail,
		SeriesCount:   verification.SeriesCount,
		Requests:      verification.Requests,
		Errors:        verification.Errors,
	}
	if verification.Requests > 0 {
		rate := verification.Errors / verification.Requests
		converted.ErrorRate = &rate
	}
	return converted
}

func AutoWatchReadEstimateFromWatches() AutoWatchReadEstimate {
	estimate := watches.EstimateReads()
	return AutoWatchReadEstimate{
		PerDeployment:     estimate.PerDeployment,
		PerRolloutBucket:  estimate.PerRolloutBucket,
		PerRecoveryBucket: estimate.PerRecoveryBucket,
		BucketMinutes:     int(watches.BucketSize / time.Minute),
	}
}

// DefinitionCheck is the check a definition states: what the server sets on a watch's copy is dropped.
func (c WatchCheckConfig) DefinitionCheck() schematypes.WatchCheckConfig {
	check := schematypes.WatchCheckConfig{Kind: schematypes.WatchCheckKind(c.Kind)}
	read := c.ProviderRead
	if read == nil {
		return check
	}
	check.ProviderRead = &schematypes.WatchProviderReadCheck{
		IntegrationID: read.IntegrationId,
		Read:          schematypes.WatchProviderReadKind(read.Read),
	}
	if ratio := read.ErrorRatio; ratio != nil {
		errorRatio := ratio.RequestErrorRatioRead()
		check.ProviderRead.ErrorRatio = &errorRatio
	}
	return check
}

func errorRatioReadFromEnt(ratio schematypes.RequestErrorRatioRead) WatchErrorRatioRead {
	return WatchErrorRatioRead{
		RequestMetric:   ratio.RequestMetric,
		ServiceMatchers: ConvertSlice(ratio.ServiceMatchers, autoWatchMatcherFromEnt),
		ErrorKind:       string(ratio.Errors.Kind),
		ErrorMatchers:   ConvertSlice(ratio.Errors.ErrorMatchers, autoWatchMatcherFromEnt),
		ErrorMetric:     ratio.Errors.ErrorMetric,
	}
}

// RequestErrorRatioRead is the counter definition the read states.
func (r WatchErrorRatioRead) RequestErrorRatioRead() schematypes.RequestErrorRatioRead {
	return schematypes.RequestErrorRatioRead{
		RequestMetric:   r.RequestMetric,
		ServiceMatchers: ConvertSlice(r.ServiceMatchers, AutoWatchLabelMatcher.watchLabelMatcher),
		Errors: schematypes.WatchErrorDefinition{
			Kind:          schematypes.WatchErrorDefinitionKind(r.ErrorKind),
			ErrorMatchers: ConvertSlice(r.ErrorMatchers, AutoWatchLabelMatcher.watchLabelMatcher),
			ErrorMetric:   r.ErrorMetric,
		},
	}
}

func (m AutoWatchLabelMatcher) watchLabelMatcher() schematypes.WatchLabelMatcher {
	return schematypes.WatchLabelMatcher{Label: m.Label, Op: schematypes.WatchMatcherOp(m.Op), Value: m.Value}
}

var watchesTags = []string{"Watches"}

var ListAutoWatchDefinitions = huma.Operation{
	OperationID: "list-auto-watch-definitions",
	Method:      http.MethodGet,
	Path:        "/auto_watch_definitions",
	Summary:     "List Auto Watch Definitions",
	Description: "Lists the definitions whose scope names the entity and the environment given, active ones first.",
	Tags:        watchesTags,
	Errors:      ErrorCodes(),
}

type ListAutoWatchDefinitionsRequest struct {
	EntityId      uuid.UUID `query:"entityId" required:"false" doc:"Keeps the definitions whose scope names the entity"`
	EnvironmentId uuid.UUID `query:"environmentId" required:"false" doc:"Keeps the definitions whose scope names the environment"`
}
type ListAutoWatchDefinitionsResponse struct {
	Body struct {
		Data         []AutoWatchDefinition `json:"data" nullable:"false"`
		ReadEstimate AutoWatchReadEstimate `json:"readEstimate" doc:"The metrics reads any watch costs, from the server's fixed windows"`
	}
}

var CreateAutoWatchDefinition = huma.Operation{
	OperationID: "create-auto-watch-definition",
	Method:      http.MethodPost,
	Path:        "/auto_watch_definitions",
	Summary:     "Create an Auto Watch Definition",
	Description: "Creates a shadow definition scoped to an environment, an entity or both, then verifies its metric definition against the metrics installation. Its watches read only once verified.",
	Tags:        watchesTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type CreateAutoWatchDefinitionRequestAttributes struct {
	Title     string           `json:"title" minLength:"1" maxLength:"200"`
	Reasoning string           `json:"reasoning,omitempty" maxLength:"4000" doc:"Why the definition exists"`
	Scope     WatchScope       `json:"scope" doc:"At least one of the environment and the entity"`
	Check     WatchCheckConfig `json:"check"`
}
type CreateAutoWatchDefinitionRequest RequestWithBodyAttributes[CreateAutoWatchDefinitionRequestAttributes]
type CreateAutoWatchDefinitionResponse ItemResponse[AutoWatchDefinition]

var UpdateAutoWatchDefinition = huma.Operation{
	OperationID: "update-auto-watch-definition",
	Method:      http.MethodPatch,
	Path:        "/auto_watch_definitions/{id}",
	Summary:     "Update an Auto Watch Definition",
	Description: "Replaces an active definition's title, reasoning, scope, metrics installation and metric definition, which clears its verification, then verifies it again. A changed scope leaves the watches it already created on their scope.",
	Tags:        watchesTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type UpdateAutoWatchDefinitionRequestAttributes struct {
	Title     string           `json:"title" minLength:"1" maxLength:"200"`
	Reasoning string           `json:"reasoning,omitempty" maxLength:"4000" doc:"Why the definition exists"`
	Scope     WatchScope       `json:"scope" doc:"At least one of the environment and the entity"`
	Check     WatchCheckConfig `json:"check"`
}
type UpdateAutoWatchDefinitionRequest IdRequestWithBody[UpdateAutoWatchDefinitionRequestAttributes]
type UpdateAutoWatchDefinitionResponse ItemResponse[AutoWatchDefinition]

var VerifyAutoWatchDefinition = huma.Operation{
	OperationID: "verify-auto-watch-definition",
	Method:      http.MethodPost,
	Path:        "/auto_watch_definitions/{id}/verify",
	Summary:     "Verify an Auto Watch Definition",
	Description: "Checks an active definition's check against its metrics installation over the last hour.",
	Tags:        watchesTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type VerifyAutoWatchDefinitionRequest IdRequest
type VerifyAutoWatchDefinitionResponse ItemResponse[AutoWatchDefinition]

var SetAutoWatchDefinitionMode = huma.Operation{
	OperationID: "set-auto-watch-definition-mode",
	Method:      http.MethodPost,
	Path:        "/auto_watch_definitions/{id}/mode",
	Summary:     "Set an Auto Watch Definition's Mode",
	Description: "Switches an active definition between shadow and notices_enabled. Enabling notices needs a verified definition. Watches keep the mode they were created with.",
	Tags:        watchesTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type SetAutoWatchDefinitionModeRequestAttributes struct {
	Mode string `json:"mode" enum:"shadow,notices_enabled"`
}
type SetAutoWatchDefinitionModeRequest IdRequestWithBody[SetAutoWatchDefinitionModeRequestAttributes]
type SetAutoWatchDefinitionModeResponse ItemResponse[AutoWatchDefinition]

var SetAutoWatchDefinitionEnabled = huma.Operation{
	OperationID: "set-auto-watch-definition-enabled",
	Method:      http.MethodPut,
	Path:        "/auto_watch_definitions/{id}/enabled",
	Summary:     "Disable or Enable an Auto Watch Definition",
	Description: "Disables a definition, or enables a disabled one whose scope's environment, if any, is active and watched. Its mode is kept.",
	Tags:        watchesTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type SetAutoWatchDefinitionEnabledRequestAttributes struct {
	Enabled bool `json:"enabled"`
}
type SetAutoWatchDefinitionEnabledRequest IdRequestWithBody[SetAutoWatchDefinitionEnabledRequestAttributes]
type SetAutoWatchDefinitionEnabledResponse ItemResponse[AutoWatchDefinition]

type (
	Watch struct {
		Id         uuid.UUID       `json:"id"`
		Attributes WatchAttributes `json:"attributes"`
	}

	WatchAttributes struct {
		AutoWatchDefinitionId     *uuid.UUID            `json:"autoWatchDefinitionId,omitempty" doc:"The definition that created the watch; absent for a standalone watch"`
		ChangePointId             *uuid.UUID            `json:"changePointId,omitempty" doc:"The change that created the watch; absent for a standalone watch"`
		Scope                     WatchScope            `json:"scope" doc:"The scope resolved when the watch was created"`
		StartsAt                  time.Time             `json:"startsAt"`
		EndsAt                    *time.Time            `json:"endsAt,omitempty" doc:"When the watch ends, or ended: no check starts after it. A stop brings it forward."`
		StopReason                *string               `json:"stopReason,omitempty" doc:"Why the watch was stopped before its end; absent unless it was"`
		Mode                      string                `json:"mode" enum:"shadow,notices_enabled" doc:"The watch's mode when it was created"`
		Status                    string                `json:"status" enum:"watching,clear,regression,recovered,recovery_unverified,unassessable" doc:"The watch's current assessment of its results"`
		Deployment                *WatchDeployment      `json:"deployment,omitempty" doc:"The deployment that created the watch; absent for a standalone watch"`
		WindowKind                *string               `json:"windowKind,omitempty" enum:"start_and_finish,finish_only,start_only" doc:"Which phases of the deployment the windows were placed from when the watch was created; absent for a standalone watch. A finish_only baseline is before the finish and may include rollout traffic."`
		BaselineStart             time.Time             `json:"baselineStart"`
		BaselineEnd               time.Time             `json:"baselineEnd"`
		EvaluationStart           time.Time             `json:"evaluationStart"`
		EvaluationEnd             time.Time             `json:"evaluationEnd"`
		EvaluationProvisional     bool                  `json:"evaluationProvisional" doc:"The evaluation end was placed without a finish and is extended once the finish arrives"`
		Check                     WatchCheckConfig      `json:"check" doc:"The definition's check when the watch was created, with its thresholds"`
		OverlappingChangePointIds []uuid.UUID           `json:"overlappingChangePointIds" nullable:"false"`
		ConfirmedAt               *time.Time            `json:"confirmedAt,omitempty" doc:"The end of the evaluation bucket that confirms the assessment's regression; absent without one"`
		RecoveryEndsAt            *time.Time            `json:"recoveryEndsAt,omitempty" doc:"The confirmed regression's recovery cap, after which it is unverified unless it recovered"`
		RegressionFinishedAt      *time.Time            `json:"regressionFinishedAt,omitempty" doc:"When the regression recovered, or went unverified; absent while its recovery is watched"`
		FirstReadAt               *time.Time            `json:"firstReadAt,omitempty" doc:"When the first provider read completed"`
		ReadsConsumed             int                   `json:"readsConsumed" doc:"Provider queries the watch sent"`
		Baseline                  WatchBaseline         `json:"baseline"`
		Evaluation                WatchEvaluationCounts `json:"evaluation"`
	}

	WatchDeployment struct {
		StartedAt     *time.Time `json:"startedAt,omitempty" doc:"The deployment's start as recorded now; a start that arrived after the watch was created changes no window"`
		FinishedAt    *time.Time `json:"finishedAt,omitempty"`
		RolloutStatus string     `json:"rolloutStatus" enum:"started,succeeded,failed"`
		VersionLabel  *string    `json:"versionLabel,omitempty"`
		RevisionSha   *string    `json:"revisionSha,omitempty"`
	}

	WatchThresholds struct {
		BucketMinutes             int     `json:"bucketMinutes"`
		BaselineMinutes           int     `json:"baselineMinutes"`
		EvaluationMinutes         int     `json:"evaluationMinutes"`
		ProvisionalRolloutMinutes int     `json:"provisionalRolloutMinutes"`
		IngestionDelaySeconds     int     `json:"ingestionDelaySeconds"`
		MinBaselineRequests       float64 `json:"minBaselineRequests"`
		MinBucketRequests         float64 `json:"minBucketRequests"`
		MinBucketErrors           float64 `json:"minBucketErrors"`
		MinRateIncrease           float64 `json:"minRateIncrease" doc:"As a fraction: 0.01 is one percentage point"`
		MinRateRatio              float64 `json:"minRateRatio"`
		ConfirmationBuckets       int     `json:"confirmationBuckets"`
		RecoveryRateRatio         float64 `json:"recoveryRateRatio" doc:"A recovery bucket is within tolerance at most this many times the baseline rate, or the baseline rate plus recoveryRateIncrease, whichever is larger"`
		RecoveryRateIncrease      float64 `json:"recoveryRateIncrease"`
		RecoveryBuckets           int     `json:"recoveryBuckets" doc:"Consecutive recovery buckets within tolerance that recover a finding"`
		RecoveryCapMinutes        int     `json:"recoveryCapMinutes" doc:"How long after confirmation recovery buckets are read; a finding not recovered by then is unverified"`
		MaxReads                  int     `json:"maxReads"`
	}

	WatchBaseline struct {
		Requests         float64  `json:"requests"`
		Errors           float64  `json:"errors"`
		ErrorRate        *float64 `json:"errorRate,omitempty" doc:"Absent with no requests"`
		ReadBuckets      int      `json:"readBuckets" doc:"Baseline buckets with counts"`
		ScheduledBuckets int      `json:"scheduledBuckets"`
	}

	WatchEvaluationCounts struct {
		ScheduledBuckets  int `json:"scheduledBuckets"`
		RecordedBuckets   int `json:"recordedBuckets"`
		AssessableBuckets int `json:"assessableBuckets" doc:"Recorded evaluation buckets whose counts were compared"`
	}

	WatchCheckResult struct {
		Phase          string                     `json:"phase" enum:"baseline,evaluation,recovery"`
		InWindow       bool                       `json:"inWindow" doc:"False for an evaluation bucket read under a provisional end the finish moved earlier; it counts toward nothing"`
		Start          time.Time                  `json:"start"`
		End            time.Time                  `json:"end"`
		Status         string                     `json:"status" enum:"succeeded,no_signal,failed" doc:"How the check's execution went: a failure says nothing about the signal, and no signal is a successful read that matched nothing"`
		Reason         string                     `json:"reason,omitempty" doc:"Why the execution failed or found no signal: a missing series, a read limit, the watch's read eligibility, or why the read failed"`
		Values         *WatchCheckValues          `json:"values,omitempty" doc:"A successful execution's values"`
		Assessment     WatchCheckResultAssessment `json:"assessment" doc:"What the result showed when the watch assessed it"`
		ProviderReadId *uuid.UUID                 `json:"providerReadId,omitempty" doc:"The provider read that filled the bucket; buckets of one range read share it"`
		Evidence       *WatchCheckResultEvidence  `json:"evidence,omitempty" doc:"The queries the provider read sent"`
	}

	WatchCheckValues struct {
		ErrorRatio *WatchErrorRatioValues `json:"errorRatio,omitempty"`
	}

	WatchErrorRatioValues struct {
		Requests  float64  `json:"requests"`
		Errors    float64  `json:"errors"`
		ErrorRate *float64 `json:"errorRate,omitempty" doc:"Absent with no requests"`
	}

	WatchCheckResultAssessment struct {
		Status string `json:"status" enum:"clear,qualifying,recovered,elevated,inadequate_traffic,missing,error"`
		Reason string `json:"reason,omitempty" doc:"Why the result was not assessed: low traffic, an unavailable baseline, or the execution's reason"`
	}

	WatchCheckResultEvidence struct {
		Datasource        string `json:"datasource"`
		RequestQuery      string `json:"requestQuery,omitempty"`
		RequestExploreUrl string `json:"requestExploreUrl,omitempty"`
		ErrorQuery        string `json:"errorQuery,omitempty"`
		ErrorExploreUrl   string `json:"errorExploreUrl,omitempty"`
	}

	WatchDetail struct {
		Watch
		Buckets     []WatchCheckResult `json:"buckets" nullable:"false"`
		Overlapping []WatchOverlap     `json:"overlapping" nullable:"false"`
		Alerts      []WatchAlert       `json:"alerts" nullable:"false"`
		Finding     *WatchFinding      `json:"finding,omitempty" doc:"The regression the watch first confirmed, with its notice decision; absent until one is confirmed"`
	}

	WatchFinding struct {
		Id                uuid.UUID `json:"id"`
		ConfirmedAt       time.Time `json:"confirmedAt" doc:"When the regression was first confirmed; a timing correction does not change it"`
		Notice            string    `json:"notice" enum:"allowed,suppressed" doc:"Whether the regression could open a situation when it was first confirmed"`
		SuppressionReason string    `json:"suppressionReason,omitempty" enum:"standalone_watch,shadow_watch,definition_disabled,definition_shadow"`
	}

	WatchOverlap struct {
		WatchId       uuid.UUID `json:"watchId"`
		ChangePointId uuid.UUID `json:"changePointId"`
		Boundary      time.Time `json:"boundary" doc:"When the overlapping deployment started, else when it finished, else where its evaluation starts"`
		Position      string    `json:"position" enum:"before_baseline,baseline,evaluation,after_evaluation" doc:"Where the overlapping deployment is relative to this watch: before its baseline with an evaluation reaching into it, inside its baseline, inside its evaluation, or after it with a baseline reaching back into it"`
		OverlapStart  time.Time `json:"overlapStart" doc:"Where the two watches' windows start to overlap"`
		OverlapEnd    time.Time `json:"overlapEnd" doc:"Where the two watches' windows stop overlapping"`
		VersionLabel  *string   `json:"versionLabel,omitempty"`
	}

	WatchAlert struct {
		InstanceId uuid.UUID  `json:"instanceId"`
		EpisodeId  uuid.UUID  `json:"episodeId"`
		Title      string     `json:"title"`
		Severity   string     `json:"severity"`
		FiredAt    time.Time  `json:"firedAt" doc:"When this firing started, inside the watch's windows"`
		EndedAt    *time.Time `json:"endedAt,omitempty"`
	}
)

func WatchFromEnt(watch *ent.Watch) Watch {
	attributes := WatchAttributes{
		AutoWatchDefinitionId:     watch.AutoWatchDefinitionID,
		ChangePointId:             watch.ChangePointID,
		Scope:                     WatchScope{EnvironmentId: watch.EnvironmentID, EntityId: watch.KnowledgeEntityID},
		StartsAt:                  watch.StartsAt,
		EndsAt:                    watch.EndsAt,
		StopReason:                watch.StopReason,
		Mode:                      watch.Mode.String(),
		Status:                    string(watch.Status),
		BaselineStart:             watch.BaselineStart,
		BaselineEnd:               watch.BaselineEnd,
		EvaluationStart:           watch.EvalStart,
		EvaluationEnd:             watch.EvalEnd,
		EvaluationProvisional:     watch.EvalEndProvisional,
		OverlappingChangePointIds: watch.OverlappingChangePointIds,
		ConfirmedAt:               watch.ConfirmedAt,
		RegressionFinishedAt:      watch.RegressionFinishedAt,
		FirstReadAt:               watch.FirstReadAt,
		ReadsConsumed:             watch.ReadsConsumed,
		Check:                     watchCheckConfigFromEnt(watch.Check),
	}
	if attributes.OverlappingChangePointIds == nil {
		attributes.OverlappingChangePointIds = []uuid.UUID{}
	}
	if kind := watch.WindowKind; kind != nil {
		windowKind := string(*kind)
		attributes.WindowKind = &windowKind
	}
	if point := watch.Edges.ChangePoint; point != nil && point.Edges.DeploymentDetails != nil {
		details := point.Edges.DeploymentDetails
		attributes.Deployment = &WatchDeployment{
			StartedAt:     details.StartedAt,
			FinishedAt:    details.FinishedAt,
			RolloutStatus: details.RolloutStatus.String(),
			VersionLabel:  details.VersionLabel,
			RevisionSha:   details.RevisionSha,
		}
	}

	attributes.Baseline.ScheduledBuckets = len(watches.BucketStarts(watch.BaselineStart, watch.BaselineEnd))
	attributes.Evaluation.ScheduledBuckets = len(watches.BucketStarts(watch.EvalStart, watch.EvalEnd))
	if watch.ConfirmedAt != nil {
		recoveryEndsAt := watches.RecoveryEndsAt(watch.Check.Thresholds(), *watch.ConfirmedAt)
		attributes.RecoveryEndsAt = &recoveryEndsAt
	}
	totals := watches.JudgeErrorRatio(watch.Check.Thresholds(), watch.EvalEnd, watch.Edges.CheckResults).Totals()
	attributes.Baseline.Requests = totals.BaselineRequests
	attributes.Baseline.Errors = totals.BaselineErrors
	attributes.Baseline.ErrorRate = totals.BaselineErrorRate()
	attributes.Baseline.ReadBuckets = totals.BaselineReadBuckets
	attributes.Evaluation.RecordedBuckets = totals.EvaluationRecorded
	attributes.Evaluation.AssessableBuckets = totals.EvaluationAssessed
	return Watch{Id: watch.ID, Attributes: attributes}
}

func WatchDetailFromRez(detail *rez.WatchDetail) WatchDetail {
	watch := detail.Watch
	converted := WatchDetail{
		Watch:       WatchFromEnt(watch),
		Buckets:     make([]WatchCheckResult, len(watch.Edges.CheckResults)),
		Overlapping: make([]WatchOverlap, len(detail.Overlapping)),
		Alerts:      ConvertSlice(detail.Alerts, watchAlertFromEnt),
	}
	if finding := watch.Edges.Finding; finding != nil {
		converted.Finding = &WatchFinding{
			Id:          finding.ID,
			ConfirmedAt: finding.ConfirmedAt,
			Notice:      finding.Notice.String(),
		}
		if reason := finding.SuppressionReason; reason != nil {
			converted.Finding.SuppressionReason = reason.String()
		}
	}
	judged := watches.JudgeErrorRatio(watch.Check.Thresholds(), watch.EvalEnd, watch.Edges.CheckResults)
	for i, result := range judged.Results {
		converted.Buckets[i] = watchCheckResultFromEnt(result, judged.Judgments[i], watch.Check, detail.Evidence)
	}
	for i, other := range detail.Overlapping {
		var startedAt, finishedAt *time.Time
		var versionLabel *string
		if point := other.Edges.ChangePoint; point != nil && point.Edges.DeploymentDetails != nil {
			details := point.Edges.DeploymentDetails
			startedAt, finishedAt, versionLabel = details.StartedAt, details.FinishedAt, details.VersionLabel
		}
		placed := watches.PlaceOverlap(watches.WatchWindows(watch), watches.WatchWindows(other), startedAt, finishedAt)
		converted.Overlapping[i] = WatchOverlap{
			WatchId:       other.ID,
			ChangePointId: *other.ChangePointID,
			VersionLabel:  versionLabel,
			Boundary:      placed.Boundary,
			OverlapStart:  placed.Start,
			OverlapEnd:    placed.End,
			Position:      string(placed.Position),
		}
	}
	return converted
}

func watchCheckResultFromEnt(result *ent.WatchCheckResult, judgment watches.Judgment, check schematypes.WatchCheckConfig, evidence map[uuid.UUID]rez.WatchReadEvidence) WatchCheckResult {
	converted := WatchCheckResult{
		InWindow:       judgment.InWindow,
		Phase:          string(result.Phase),
		Start:          result.BucketStart,
		End:            result.BucketEnd,
		Status:         string(result.Status),
		Assessment:     WatchCheckResultAssessment{Status: string(judgment.Status), Reason: string(judgment.Reason)},
		ProviderReadId: result.ProviderReadID,
	}
	if result.Reason != nil {
		converted.Reason = string(*result.Reason)
	}
	if values := result.Values.ErrorRatio; values != nil {
		converted.Values = &WatchCheckValues{ErrorRatio: &WatchErrorRatioValues{
			Requests:  values.Requests,
			Errors:    values.Errors,
			ErrorRate: values.ErrorRate,
		}}
	}
	if result.ProviderReadID == nil {
		return converted
	}
	read, found := evidence[*result.ProviderReadID]
	if !found {
		return converted
	}
	converted.Evidence = &WatchCheckResultEvidence{}
	if check.ProviderRead != nil {
		converted.Evidence.Datasource = check.ProviderRead.Datasource
	}
	if read.Requests != nil {
		converted.Evidence.RequestQuery = read.Requests.Query
		converted.Evidence.RequestExploreUrl = read.Requests.ExploreURL
	}
	if read.Errors != nil {
		converted.Evidence.ErrorQuery = read.Errors.Query
		converted.Evidence.ErrorExploreUrl = read.Errors.ExploreURL
	}
	return converted
}

func watchAlertFromEnt(firing *ent.AlertInstance) WatchAlert {
	alert := WatchAlert{
		InstanceId: firing.ID,
		EpisodeId:  firing.AlertEpisodeID,
		Severity:   string(firing.Severity),
		FiredAt:    firing.FiredAt,
		EndedAt:    firing.EndedAt,
	}
	if episode := firing.Edges.Episode; episode != nil && episode.Edges.AlertDefinition != nil {
		alert.Title = episode.Edges.AlertDefinition.Title
	}
	return alert
}

var ListWatches = huma.Operation{
	OperationID: "list-watches",
	Method:      http.MethodGet,
	Path:        "/watches",
	Summary:     "List Watches",
	Description: "Lists the matching watches, latest start first, whatever they found.",
	Tags:        watchesTags,
	Errors:      ErrorCodes(),
}

type ListWatchesRequest struct {
	PaginationRequest
	AutoWatchDefinitionId uuid.UUID `query:"autoWatchDefinitionId" required:"false" doc:"Keeps the watches the definition created"`
	EntityId              uuid.UUID `query:"entityId" required:"false" doc:"Keeps the watches whose scope names the entity"`
	EnvironmentId         uuid.UUID `query:"environmentId" required:"false" doc:"Keeps the watches whose scope names the environment"`
}
type ListWatchesResponse PaginatedResponse[Watch]

var GetWatch = huma.Operation{
	OperationID: "get-watch",
	Method:      http.MethodGet,
	Path:        "/watches/{id}",
	Summary:     "Get a Watch",
	Description: "Gets a watch with its buckets, the deployments overlapping it and the alerts of its scope's entity that fired during its windows.",
	Tags:        watchesTags,
	Errors:      ErrorCodes(),
}

type GetWatchRequest IdRequest
type GetWatchResponse ItemResponse[WatchDetail]
