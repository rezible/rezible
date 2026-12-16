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
	"github.com/rezible/rezible/pkg/entityhealth"
)

type EntityHealthHandler interface {
	GetEntityHealth(context.Context, *GetEntityHealthRequest) (*GetEntityHealthResponse, error)
	ListEntityHealthAssessments(context.Context, *ListEntityHealthAssessmentsRequest) (*ListEntityHealthAssessmentsResponse, error)
	GetEntityHealthAssessment(context.Context, *GetEntityHealthAssessmentRequest) (*GetEntityHealthAssessmentResponse, error)

	GetEntityHealthProfile(context.Context, *GetEntityHealthProfileRequest) (*GetEntityHealthProfileResponse, error)
	VerifyEntityHealthBinding(context.Context, *VerifyEntityHealthBindingRequest) (*VerifyEntityHealthBindingResponse, error)
	SaveEntityHealthProfile(context.Context, *SaveEntityHealthProfileRequest) (*SaveEntityHealthProfileResponse, error)
}

func (o operations) RegisterEntityHealth(api huma.API) {
	huma.Register(api, GetEntityHealth, o.GetEntityHealth)
	huma.Register(api, ListEntityHealthAssessments, o.ListEntityHealthAssessments)
	huma.Register(api, GetEntityHealthAssessment, o.GetEntityHealthAssessment)

	huma.Register(api, GetEntityHealthProfile, o.GetEntityHealthProfile)
	huma.Register(api, VerifyEntityHealthBinding, o.VerifyEntityHealthBinding)
	huma.Register(api, SaveEntityHealthProfile, o.SaveEntityHealthProfile)
}

type (
	// EntityHealth is an entity's health in one environment, derived when it was requested.
	EntityHealth struct {
		EntityId       uuid.UUID                 `json:"entityId" doc:"The entity, after any merge"`
		EnvironmentId  uuid.UUID                 `json:"environmentId"`
		AsOf           time.Time                 `json:"asOf" doc:"When the health was derived; every check's status is at this time"`
		ProfileState   string                    `json:"profileState" enum:"unconfigured,enabled,disabled,retired"`
		ProfileId      *uuid.UUID                `json:"profileId,omitempty"`
		ProfileVersion int                       `json:"profileVersion" doc:"The profile's current version; 0 when unconfigured"`
		Verdict        string                    `json:"verdict" enum:"healthy,unhealthy,unknown"`
		Reasons        []string                  `json:"reasons" nullable:"false"`
		Covered        int                       `json:"covered" doc:"Checks with fresh, valid and sufficient evidence"`
		Total          int                       `json:"total" doc:"Checks of the profile's current version"`
		Checks         []EntityHealthCheckStatus `json:"checks" nullable:"false"`
	}

	// EntityHealthCheckStatus is a check's current status, beside its latest recorded assessment.
	EntityHealthCheckStatus struct {
		Check   EntityHealthCheck `json:"check"`
		Verdict string            `json:"verdict" enum:"healthy,unhealthy,unknown" doc:"The check's current verdict"`
		Reasons []string          `json:"reasons" nullable:"false"`
		Covered bool              `json:"covered" doc:"Whether the check's evidence is fresh, valid and sufficient now"`
		// Latest is history: its verdict is what was recorded at measurement time, which may no longer hold.
		Latest   *EntityHealthAssessmentAttributes `json:"latest,omitempty" doc:"The check's latest assessment in the profile's current version, as recorded; absent before the first sample"`
		LatestId *uuid.UUID                        `json:"latestId,omitempty" doc:"Get the latest assessment with its sources from get-entity-health-assessment"`
	}

	EntityHealthCheck struct {
		Id             uuid.UUID                `json:"id"`
		Name           string                   `json:"name"`
		Responsibility string                   `json:"responsibility"`
		SegmentId      *uuid.UUID               `json:"segmentId,omitempty" doc:"The segment of the environment the check reads; absent for the whole environment"`
		Config         EntityHealthCheckConfig  `json:"config"`
		Attribution    *EntityHealthAttribution `json:"attribution,omitempty" doc:"The manager's confirmation of the subject the read isolates"`
		Invalidation   string                   `json:"invalidation,omitempty" enum:"datasource_changed,segment_archived,integration_removed,entity_merged" doc:"Why the binding was recorded as invalid; the check reads nothing until previewed and confirmed again"`
		NextSampleAt   *time.Time               `json:"nextSampleAt,omitempty" doc:"When the check's next poll is due; absent while it does not poll"`
	}

	EntityHealthCheckConfig struct {
		Kind              string                               `json:"kind" enum:"request_error_ratio"`
		RequestErrorRatio *EntityHealthRequestErrorRatioConfig `json:"requestErrorRatio,omitempty" doc:"Set for a request_error_ratio check"`
	}

	EntityHealthRequestErrorRatioConfig struct {
		IntegrationId uuid.UUID           `json:"integrationId" doc:"A metrics installation that reads watch metrics"`
		Datasource    string              `json:"datasource" doc:"The installation's datasource the read was previewed against"`
		Read          WatchErrorRatioRead `json:"read"`
		MaxErrorRatio float64             `json:"maxErrorRatio" minimum:"0" maximum:"1" doc:"The most errors over requests each five-minute bucket may have"`
		MinRequests   float64             `json:"minRequests,omitempty" minimum:"0" doc:"The requests a five-minute bucket needs to be judged; 0 for the default of 100"`
	}

	EntityHealthAttribution struct {
		ConfirmedBy   uuid.UUID  `json:"confirmedBy"`
		ConfirmedAt   time.Time  `json:"confirmedAt"`
		EntityId      uuid.UUID  `json:"entityId"`
		EnvironmentId uuid.UUID  `json:"environmentId"`
		SegmentId     *uuid.UUID `json:"segmentId,omitempty"`
	}

	EntityHealthAssessment struct {
		Id         uuid.UUID                        `json:"id"`
		Attributes EntityHealthAssessmentAttributes `json:"attributes"`
	}

	// EntityHealthAssessmentAttributes is a decision as recorded at measurement time, with the rule it judged.
	// Expiry and later edits never change it.
	EntityHealthAssessmentAttributes struct {
		ProfileId       uuid.UUID               `json:"profileId"`
		ProfileVersion  int                     `json:"profileVersion"`
		CheckId         uuid.UUID               `json:"checkId"`
		CheckName       string                  `json:"checkName" doc:"The check's name now"`
		SubjectEntityId uuid.UUID               `json:"subjectEntityId" doc:"The entity the profile named when the assessment was recorded"`
		EnvironmentId   uuid.UUID               `json:"environmentId"`
		SegmentId       *uuid.UUID              `json:"segmentId,omitempty"`
		Config          EntityHealthCheckConfig `json:"config" doc:"The rule as it was when judged"`
		RecordedVerdict string                  `json:"recordedVerdict" enum:"healthy,unhealthy,unknown" doc:"The verdict at measurement time, not current health"`
		Reasons         []string                `json:"reasons" nullable:"false"`
		Sufficient      bool                    `json:"sufficient"`
		Evidence        EntityHealthEvidence    `json:"evidence"`
		EvidenceAt      time.Time               `json:"evidenceAt"`
		RecordedAt      time.Time               `json:"recordedAt"`
		ValidUntil      time.Time               `json:"validUntil"`
	}

	EntityHealthEvidence struct {
		Kind              string                                 `json:"kind" enum:"request_error_ratio"`
		RequestErrorRatio *EntityHealthRequestErrorRatioEvidence `json:"requestErrorRatio,omitempty"`
	}

	EntityHealthRequestErrorRatioEvidence struct {
		Older          EntityHealthBucket `json:"older"`
		Newer          EntityHealthBucket `json:"newer"`
		ProviderReadId *uuid.UUID         `json:"providerReadId,omitempty" doc:"The provider read of both buckets; absent when none was sent"`
	}

	EntityHealthBucket struct {
		Start    time.Time `json:"start"`
		End      time.Time `json:"end"`
		Result   string    `json:"result" enum:"pass,breach,gap"`
		Reason   string    `json:"reason,omitempty" doc:"Why a gap could not be judged"`
		Requests *float64  `json:"requests,omitempty" doc:"Absent when the provider returned no valid count"`
		Errors   *float64  `json:"errors,omitempty"`
	}

	EntityHealthAssessmentDetail struct {
		EntityHealthAssessment
		Sources *EntityHealthSources `json:"sources,omitempty" doc:"The queries the assessment's provider read sent; absent when none was sent"`
	}

	EntityHealthSources struct {
		Datasource        string `json:"datasource"`
		RequestQuery      string `json:"requestQuery,omitempty"`
		RequestExploreUrl string `json:"requestExploreUrl,omitempty"`
		ErrorQuery        string `json:"errorQuery,omitempty"`
		ErrorExploreUrl   string `json:"errorExploreUrl,omitempty"`
	}

	// EntityHealthProfileView is a profile as a manager edits it, with what enabling it needs and what it costs.
	EntityHealthProfileView struct {
		EntityId      uuid.UUID               `json:"entityId"`
		EnvironmentId uuid.UUID               `json:"environmentId"`
		Profile       *EntityHealthProfile    `json:"profile,omitempty" doc:"Absent when the entity has no profile in the environment"`
		Version       int                     `json:"version" doc:"The version to save against; 0 creates the profile"`
		Eligibility   EntityHealthEligibility `json:"eligibility"`
		Cost          EntityHealthCost        `json:"cost"`
	}

	EntityHealthProfile struct {
		Id          uuid.UUID           `json:"id"`
		Version     int                 `json:"version"`
		Enabled     bool                `json:"enabled"`
		ActivatedAt *time.Time          `json:"activatedAt,omitempty" doc:"When the current version began polling; absent while disabled"`
		Checks      []EntityHealthCheck `json:"checks" nullable:"false"`
	}

	EntityHealthEligibility struct {
		EnvironmentWatchMode string `json:"environmentWatchMode" enum:"watched,passive"`
		EnvironmentArchived  bool   `json:"environmentArchived"`
		// InvalidBindings holds every invalid binding known now, including those found since it was recorded.
		InvalidBindings    []EntityHealthInvalidBinding `json:"invalidBindings" nullable:"false" doc:"Checks that need a preview and confirmation before the profile can be enabled"`
		OtherEnabledChecks int                          `json:"otherEnabledChecks" doc:"Checks the organization's other profiles poll"`
		MaxEnabledChecks   int                          `json:"maxEnabledChecks" doc:"The most checks an organization can poll"`
	}

	EntityHealthInvalidBinding struct {
		CheckId      uuid.UUID `json:"checkId"`
		Invalidation string    `json:"invalidation" enum:"datasource_changed,segment_archived,integration_removed,entity_merged"`
	}

	EntityHealthCost struct {
		PollMinutes         int `json:"pollMinutes"`
		ReadsPerCheckPerDay int `json:"readsPerCheckPerDay" doc:"Range reads one enabled check makes in a day of normal operation"`
		QueriesPerRead      int `json:"queriesPerRead" doc:"The most counter queries one range read sends"`
		ReadsPerDay         int `json:"readsPerDay" doc:"Range reads the profile's checks make in a day when enabled"`
		MaxQueriesPerDay    int `json:"maxQueriesPerDay" doc:"The most counter queries the profile's checks send in a day when enabled, before verification and retries"`
	}

	EntityHealthBindingPreview struct {
		EntityId      uuid.UUID             `json:"entityId"`
		EnvironmentId uuid.UUID             `json:"environmentId"`
		SegmentId     *uuid.UUID            `json:"segmentId,omitempty"`
		IntegrationId uuid.UUID             `json:"integrationId"`
		Datasource    string                `json:"datasource" doc:"The datasource the read was checked against; save the check with it"`
		Read          WatchErrorRatioRead   `json:"read"`
		Verification  AutoWatchVerification `json:"verification"`
		SeriesSample  []map[string]string   `json:"seriesSample" nullable:"false" doc:"Up to five matched request series, each with only the labels the read's matchers name. A preview cannot show that the selectors exclude series it did not see."`
		Warnings      []string              `json:"warnings" nullable:"false" enum:"zero_traffic" doc:"zero_traffic: the matched series had no requests recently, so buckets lack traffic until requests arrive"`
	}
)

func EntityHealthFromRez(health *rez.EntityHealth) EntityHealth {
	converted := EntityHealth{
		EntityId:      health.Scope.EntityID,
		EnvironmentId: health.Scope.EnvironmentID,
		AsOf:          health.AsOf,
		ProfileState:  string(health.ProfileState),
		Verdict:       string(health.Verdict),
		Reasons:       entityHealthReasons(health.Reasons),
		Covered:       health.Covered,
		Total:         health.Total,
		Checks:        make([]EntityHealthCheckStatus, len(health.Checks)),
	}
	if profile := health.Profile; profile != nil {
		converted.ProfileId = &profile.ID
		converted.ProfileVersion = profile.Version
	}
	for i, status := range health.Checks {
		converted.Checks[i] = EntityHealthCheckStatus{
			Check:   entityHealthCheckFromEnt(status.Check),
			Verdict: string(status.Verdict),
			Reasons: entityHealthReasons(status.Reasons),
			Covered: status.Covered,
		}
		if latest := status.Latest; latest != nil {
			attributes := entityHealthAssessmentAttributes(latest, status.Check)
			converted.Checks[i].Latest = &attributes
			converted.Checks[i].LatestId = &latest.ID
		}
	}
	return converted
}

func EntityHealthAssessmentFromEnt(assessment *ent.EntityHealthAssessment) EntityHealthAssessment {
	return EntityHealthAssessment{Id: assessment.ID, Attributes: entityHealthAssessmentAttributes(assessment, assessment.Edges.Check)}
}

func EntityHealthAssessmentDetailFromRez(detail *rez.EntityHealthAssessmentDetail) EntityHealthAssessmentDetail {
	converted := EntityHealthAssessmentDetail{EntityHealthAssessment: EntityHealthAssessmentFromEnt(detail.Assessment)}
	if evidence := detail.Evidence; evidence != nil {
		sources := &EntityHealthSources{}
		if objective := detail.Assessment.Config.RequestErrorRatio; objective != nil {
			sources.Datasource = objective.Datasource
		}
		if evidence.Requests != nil {
			sources.RequestQuery = evidence.Requests.Query
			sources.RequestExploreUrl = evidence.Requests.ExploreURL
		}
		if evidence.Errors != nil {
			sources.ErrorQuery = evidence.Errors.Query
			sources.ErrorExploreUrl = evidence.Errors.ExploreURL
		}
		converted.Sources = sources
	}
	return converted
}

func EntityHealthProfileViewFromRez(view *rez.EntityHealthProfileView) EntityHealthProfileView {
	converted := EntityHealthProfileView{
		EntityId:      view.Scope.EntityID,
		EnvironmentId: view.Scope.EnvironmentID,
		Eligibility: EntityHealthEligibility{
			EnvironmentWatchMode: view.Environment.WatchMode.String(),
			EnvironmentArchived:  view.Environment.ArchivedAt != nil,
			InvalidBindings:      []EntityHealthInvalidBinding{},
			OtherEnabledChecks:   view.OtherEnabledChecks,
			MaxEnabledChecks:     view.MaxEnabledChecks,
		},
	}
	checks := 0
	if profile := view.Profile; profile != nil {
		converted.Profile = EntityHealthProfileFromEnt(profile)
		converted.Version = profile.Version
		checks = len(profile.Edges.Checks)
		for _, check := range profile.Edges.Checks {
			if invalidation, invalid := view.InvalidBindings[check.ID]; invalid {
				converted.Eligibility.InvalidBindings = append(converted.Eligibility.InvalidBindings, EntityHealthInvalidBinding{
					CheckId:      check.ID,
					Invalidation: string(invalidation),
				})
			}
		}
	}
	converted.Cost = EntityHealthCost{
		PollMinutes:         int(entityhealth.PollInterval / time.Minute),
		ReadsPerCheckPerDay: entityhealth.ReadsPerDay,
		QueriesPerRead:      entityhealth.QueriesPerRead,
		ReadsPerDay:         checks * entityhealth.ReadsPerDay,
		MaxQueriesPerDay:    checks * entityhealth.ReadsPerDay * entityhealth.QueriesPerRead,
	}
	return converted
}

func EntityHealthProfileFromEnt(profile *ent.EntityHealthProfile) *EntityHealthProfile {
	return &EntityHealthProfile{
		Id:          profile.ID,
		Version:     profile.Version,
		Enabled:     profile.Enabled,
		ActivatedAt: profile.ActivatedAt,
		Checks:      ConvertSlice(profile.Edges.Checks, entityHealthCheckFromEnt),
	}
}

func EntityHealthBindingPreviewFromRez(preview *rez.EntityHealthBindingPreview) EntityHealthBindingPreview {
	converted := EntityHealthBindingPreview{
		EntityId:      preview.Scope.EntityID,
		EnvironmentId: preview.Scope.EnvironmentID,
		SegmentId:     preview.SegmentID,
		IntegrationId: preview.IntegrationID,
		Datasource:    preview.Verification.Datasource,
		Read:          errorRatioReadFromEnt(preview.Read),
		Verification:  *autoWatchVerificationFromEnt(preview.Verification),
		SeriesSample:  preview.SeriesSample,
		Warnings:      []string{},
	}
	if converted.SeriesSample == nil {
		converted.SeriesSample = []map[string]string{}
	}
	if preview.ZeroTraffic {
		converted.Warnings = append(converted.Warnings, "zero_traffic")
	}
	return converted
}

func entityHealthCheckFromEnt(check *ent.EntityHealthCheck) EntityHealthCheck {
	converted := EntityHealthCheck{
		Id:             check.ID,
		Name:           check.Name,
		Responsibility: check.Responsibility,
		SegmentId:      check.EnvironmentSegmentID,
		Config:         entityHealthCheckConfigFromEnt(check.Config),
		NextSampleAt:   check.NextDueAt,
	}
	if attribution := check.Attribution; attribution.ConfirmedAt != (time.Time{}) {
		converted.Attribution = &EntityHealthAttribution{
			ConfirmedBy:   attribution.ConfirmedBy,
			ConfirmedAt:   attribution.ConfirmedAt,
			EntityId:      attribution.EntityID,
			EnvironmentId: attribution.EnvironmentID,
			SegmentId:     attribution.SegmentID,
		}
	}
	if check.Invalidation != nil {
		converted.Invalidation = string(*check.Invalidation)
	}
	return converted
}

func entityHealthCheckConfigFromEnt(config schematypes.EntityHealthCheckConfig) EntityHealthCheckConfig {
	converted := EntityHealthCheckConfig{Kind: string(config.Kind)}
	if objective := config.RequestErrorRatio; objective != nil {
		converted.RequestErrorRatio = &EntityHealthRequestErrorRatioConfig{
			IntegrationId: objective.IntegrationID,
			Datasource:    objective.Datasource,
			Read:          errorRatioReadFromEnt(objective.Read),
			MaxErrorRatio: objective.MaxErrorRatio,
			MinRequests:   objective.MinRequests,
		}
	}
	return converted
}

// HealthCheckConfig is the configuration the request states.
func (c EntityHealthCheckConfig) HealthCheckConfig() schematypes.EntityHealthCheckConfig {
	config := schematypes.EntityHealthCheckConfig{Kind: schematypes.EntityHealthCheckKind(c.Kind)}
	if objective := c.RequestErrorRatio; objective != nil {
		config.RequestErrorRatio = &schematypes.RequestErrorRatioObjectiveConfig{
			IntegrationID: objective.IntegrationId,
			Datasource:    objective.Datasource,
			Read:          objective.Read.RequestErrorRatioRead(),
			MaxErrorRatio: objective.MaxErrorRatio,
			MinRequests:   objective.MinRequests,
		}
	}
	return config
}

// entityHealthAssessmentAttributes converts the assessment; check is its check, nil when not loaded.
func entityHealthAssessmentAttributes(assessment *ent.EntityHealthAssessment, check *ent.EntityHealthCheck) EntityHealthAssessmentAttributes {
	attributes := EntityHealthAssessmentAttributes{
		ProfileId:       assessment.ProfileID,
		ProfileVersion:  assessment.ProfileVersion,
		CheckId:         assessment.CheckID,
		SubjectEntityId: assessment.SubjectEntityID,
		EnvironmentId:   assessment.EnvironmentID,
		SegmentId:       assessment.EnvironmentSegmentID,
		Config:          entityHealthCheckConfigFromEnt(assessment.Config),
		RecordedVerdict: string(assessment.Verdict),
		Reasons:         entityHealthReasons(assessment.Reasons),
		Sufficient:      assessment.Sufficient,
		Evidence:        EntityHealthEvidence{Kind: string(assessment.Evidence.Kind)},
		EvidenceAt:      assessment.EvidenceAt,
		RecordedAt:      assessment.RecordedAt,
		ValidUntil:      assessment.ValidUntil,
	}
	if check != nil {
		attributes.CheckName = check.Name
	}
	if pair := assessment.Evidence.RequestErrorRatio; pair != nil {
		attributes.Evidence.RequestErrorRatio = &EntityHealthRequestErrorRatioEvidence{
			Older:          entityHealthBucketFromEnt(pair.Older),
			Newer:          entityHealthBucketFromEnt(pair.Newer),
			ProviderReadId: pair.ProviderReadID,
		}
	}
	return attributes
}

func entityHealthBucketFromEnt(bucket schematypes.RequestErrorRatioBucket) EntityHealthBucket {
	return EntityHealthBucket{
		Start:    bucket.Start,
		End:      bucket.End,
		Result:   string(bucket.Result),
		Reason:   string(bucket.Reason),
		Requests: bucket.Requests,
		Errors:   bucket.Errors,
	}
}

func entityHealthReasons(reasons []schematypes.EntityHealthReason) []string {
	converted := make([]string, len(reasons))
	for i, reason := range reasons {
		converted[i] = string(reason)
	}
	return converted
}

var entityHealthTags = []string{"Entity Health"}

var GetEntityHealth = huma.Operation{
	OperationID: "get-entity-health",
	Method:      http.MethodGet,
	Path:        "/knowledge/entities/{id}/health",
	Summary:     "Get Entity Health",
	Description: "Derives the entity's health in the environment now from each check's latest assessment. Evidence expires on every read, whether or not polling runs. Makes no provider call.",
	Tags:        entityHealthTags,
	Errors:      ErrorCodes(),
}

type GetEntityHealthRequest struct {
	Id            uuid.UUID `path:"id"`
	EnvironmentId uuid.UUID `query:"environmentId" required:"true"`
}
type GetEntityHealthResponse ItemResponse[EntityHealth]

var ListEntityHealthAssessments = huma.Operation{
	OperationID: "list-entity-health-assessments",
	Method:      http.MethodGet,
	Path:        "/knowledge/entities/{id}/health/assessments",
	Summary:     "List Entity Health Assessments",
	Description: "Lists the assessments recorded for the entity in the environment, newest evidence first, across every version of its profile. Each is history: its verdict is what was recorded at measurement time.",
	Tags:        entityHealthTags,
	Errors:      ErrorCodes(),
}

type ListEntityHealthAssessmentsRequest struct {
	Id            uuid.UUID `path:"id"`
	EnvironmentId uuid.UUID `query:"environmentId" required:"true"`
	CheckId       uuid.UUID `query:"checkId" required:"false" doc:"Keeps one check's assessments"`
	PaginationRequest
}
type ListEntityHealthAssessmentsResponse PaginatedResponse[EntityHealthAssessment]

var GetEntityHealthAssessment = huma.Operation{
	OperationID: "get-entity-health-assessment",
	Method:      http.MethodGet,
	Path:        "/entity-health/assessments/{id}",
	Summary:     "Get Entity Health Assessment",
	Description: "Gets a recorded assessment with the rule it judged, its bucket results and reasons, and the queries its provider read sent.",
	Tags:        entityHealthTags,
	Errors:      ErrorCodes(),
}

type GetEntityHealthAssessmentRequest IdRequest
type GetEntityHealthAssessmentResponse ItemResponse[EntityHealthAssessmentDetail]

var GetEntityHealthProfile = huma.Operation{
	OperationID: "get-entity-health-profile",
	Method:      http.MethodGet,
	Path:        "/knowledge/entities/{id}/health/profile",
	Summary:     "Get Entity Health Profile",
	Description: "Gets the entity's health profile in the environment for a manager to edit, with what enabling it needs and its estimated query cost.",
	Tags:        entityHealthTags,
	Errors:      ErrorCodes(),
	Security:    ManageOrganizationSecurity,
}

type GetEntityHealthProfileRequest struct {
	Id            uuid.UUID `path:"id"`
	EnvironmentId uuid.UUID `query:"environmentId" required:"true"`
}
type GetEntityHealthProfileResponse ItemResponse[EntityHealthProfileView]

var VerifyEntityHealthBinding = huma.Operation{
	OperationID: "verify-entity-health-binding",
	Method:      http.MethodPost,
	Path:        "/knowledge/entities/{id}/health/verify",
	Summary:     "Verify an Entity Health Binding",
	Description: "Previews what a check's read selects in its installation's current datasource, for the manager to confirm the entity, environment and segment it isolates. Stores nothing.",
	Tags:        entityHealthTags,
	Errors:      ErrorCodes(http.StatusConflict),
	Security:    ManageOrganizationSecurity,
}

type VerifyEntityHealthBindingAttributes struct {
	EnvironmentId uuid.UUID           `json:"environmentId"`
	SegmentId     *uuid.UUID          `json:"segmentId,omitempty" doc:"The segment of the environment the read is confined to"`
	IntegrationId uuid.UUID           `json:"integrationId"`
	Read          WatchErrorRatioRead `json:"read"`
}
type VerifyEntityHealthBindingRequest IdRequestWithBody[VerifyEntityHealthBindingAttributes]
type VerifyEntityHealthBindingResponse ItemResponse[EntityHealthBindingPreview]

var SaveEntityHealthProfile = huma.Operation{
	OperationID: "save-entity-health-profile",
	Method:      http.MethodPut,
	Path:        "/knowledge/entities/{id}/health/profile",
	Summary:     "Save an Entity Health Profile",
	Description: "Creates or replaces the entity's health profile in the environment and chooses whether it polls, at the expected version. Every effective change starts a new version, which resets current evidence for every check. A version conflict changes nothing.",
	Tags:        entityHealthTags,
	Errors:      ErrorCodes(http.StatusConflict),
	Security:    ManageOrganizationSecurity,
}

type SaveEntityHealthProfileAttributes struct {
	EnvironmentId   uuid.UUID                    `json:"environmentId"`
	ExpectedVersion int                          `json:"expectedVersion" minimum:"0" doc:"The version edited; 0 creates the profile"`
	Enabled         bool                         `json:"enabled"`
	Checks          []SaveEntityHealthCheckInput `json:"checks" minItems:"1"`
}

type SaveEntityHealthCheckInput struct {
	Id             *uuid.UUID              `json:"id,omitempty" doc:"Keeps an existing check of the profile; absent adds one"`
	Name           string                  `json:"name" minLength:"1" maxLength:"200"`
	Responsibility string                  `json:"responsibility,omitempty" maxLength:"4000"`
	SegmentId      *uuid.UUID              `json:"segmentId,omitempty"`
	Config         EntityHealthCheckConfig `json:"config"`
	ScopeConfirmed bool                    `json:"scopeConfirmed" doc:"Confirms the previewed read isolates the entity, environment and segment. A new or changed binding, or an invalid one being enabled, needs it."`
}

type SaveEntityHealthProfileRequest IdRequestWithBody[SaveEntityHealthProfileAttributes]
type SaveEntityHealthProfileResponse ItemResponse[EntityHealthProfile]
