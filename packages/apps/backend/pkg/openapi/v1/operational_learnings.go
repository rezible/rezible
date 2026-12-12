package v1

import (
	"cmp"
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	ol "github.com/rezible/rezible/ent/operationallearning"
	"github.com/rezible/rezible/pkg/learnings"
)

type OperationalLearningsHandler interface {
	ListOperationalLearnings(context.Context, *ListOperationalLearningsRequest) (*ListOperationalLearningsResponse, error)
	CreateOperationalLearning(context.Context, *CreateOperationalLearningRequest) (*CreateOperationalLearningResponse, error)
	GetOperationalLearning(context.Context, *GetOperationalLearningRequest) (*GetOperationalLearningResponse, error)
	ConfirmOperationalLearning(context.Context, *ConfirmOperationalLearningRequest) (*ConfirmOperationalLearningResponse, error)
	SupersedeOperationalLearning(context.Context, *SupersedeOperationalLearningRequest) (*SupersedeOperationalLearningResponse, error)
	RetireOperationalLearning(context.Context, *RetireOperationalLearningRequest) (*RetireOperationalLearningResponse, error)
	AcceptProposedOperationalLearning(context.Context, *AcceptProposedOperationalLearningRequest) (*AcceptProposedOperationalLearningResponse, error)
	FlagOperationalLearning(context.Context, *FlagOperationalLearningRequest) (*FlagOperationalLearningResponse, error)
	RecallOperationalMemory(context.Context, *RecallOperationalMemoryRequest) (*RecallOperationalMemoryResponse, error)
}

func (o operations) RegisterOperationalLearnings(api huma.API) {
	huma.Register(api, ListOperationalLearnings, o.ListOperationalLearnings)
	huma.Register(api, CreateOperationalLearning, o.CreateOperationalLearning)
	huma.Register(api, GetOperationalLearning, o.GetOperationalLearning)
	huma.Register(api, ConfirmOperationalLearning, o.ConfirmOperationalLearning)
	huma.Register(api, SupersedeOperationalLearning, o.SupersedeOperationalLearning)
	huma.Register(api, RetireOperationalLearning, o.RetireOperationalLearning)
	huma.Register(api, AcceptProposedOperationalLearning, o.AcceptProposedOperationalLearning)
	huma.Register(api, FlagOperationalLearning, o.FlagOperationalLearning)
	huma.Register(api, RecallOperationalMemory, o.RecallOperationalMemory)
}

func (o operations) RegisterOperationalLearningEnums(api huma.API) {
	registerEnumAlias[ol.Kind, operationalLearningKindSchema](api)
	registerEnumAlias[ol.Origin, operationalLearningOriginSchema](api)
	registerEnumAlias[ol.Status, operationalLearningStatusSchema](api)
}

type operationalLearningKindSchema ol.Kind

func (operationalLearningKindSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(ol.KindValues)
}

type operationalLearningOriginSchema ol.Origin

func (operationalLearningOriginSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(ol.OriginValues)
}

type operationalLearningStatusSchema ol.Status

func (operationalLearningStatusSchema) Schema(huma.Registry) *huma.Schema {
	return makeEnumStringSchema(ol.StatusValues)
}

type (
	OperationalLearning struct {
		Id         uuid.UUID                     `json:"id"`
		Attributes OperationalLearningAttributes `json:"attributes"`
	}

	OperationalLearningAttributes struct {
		Kind                    ol.Kind                            `json:"kind"`
		Origin                  ol.Origin                          `json:"origin"`
		Body                    string                             `json:"body"`
		ApplicabilityConditions *string                            `json:"applicabilityConditions,omitempty"`
		Environment             *Expandable[EnvironmentAttributes] `json:"environment,omitempty" doc:"The one environment the learning applies in; absent when it applies in every environment"`
		Playbook                *OperationalLearningPlaybook       `json:"playbook,omitempty"`
		AuthorUserId            *uuid.UUID                         `json:"authorUserId,omitempty" doc:"The user who wrote a human learning"`
		Status                  ol.Status                          `json:"status"`
		SupersededById          *uuid.UUID                         `json:"supersededById,omitempty"`
		RetiredAt               *time.Time                         `json:"retiredAt,omitempty"`
		RetiredReason           *string                            `json:"retiredReason,omitempty"`
		ConfirmedAt             *time.Time                         `json:"confirmedAt,omitempty"`
		ConfirmedByUserId       *uuid.UUID                         `json:"confirmedByUserId,omitempty"`
		DisputedAt              *time.Time                         `json:"disputedAt,omitempty"`
		OpenContradictions      []OperationalLearningContradiction `json:"openContradictions" doc:"The contradicting evidence recorded since the learning was disputed, newest first"`
		PendingReview           *OperationalLearningReview         `json:"pendingReview,omitempty" doc:"The learning's conflict waiting for a member in Home, with the engineer's flag if it was flagged"`
		ProposedReplacement     *string                            `json:"proposedReplacement,omitempty" doc:"The text accepting the conflict's proposal would replace the learning with: the newest open contradiction's, else the flag's"`
		LastVerifiedAt          time.Time                          `json:"lastVerifiedAt"`
		CorroborationCount      int                                `json:"corroborationCount"`
		Subjects                []OperationalLearningSubject       `json:"subjects"`
		Evidence                []OperationalLearningEvidence      `json:"evidence"`
		CreatedAt               time.Time                          `json:"createdAt"`
	}

	OperationalLearningContradiction struct {
		Id           uuid.UUID   `json:"id"`
		Rationale    string      `json:"rationale"`
		ProposedBody *string     `json:"proposedBody,omitempty"`
		EvidenceIds  []uuid.UUID `json:"evidenceIds"`
		// SourceKind and SourceId are what the extraction that found the contradiction read: a closed situation or
		// an outcome verification.
		SourceKind string    `json:"sourceKind" enum:"situation,outcome_verification"`
		SourceId   uuid.UUID `json:"sourceId"`
		CreatedAt  time.Time `json:"createdAt"`
	}

	OperationalLearningReview struct {
		Id               uuid.UUID  `json:"id"`
		FlaggedByUserId  *uuid.UUID `json:"flaggedByUserId,omitempty"`
		FlaggedByName    *string    `json:"flaggedByName,omitempty"`
		FlagRationale    *string    `json:"flagRationale,omitempty"`
		FlagProposedBody *string    `json:"flagProposedBody,omitempty"`
		CreatedAt        time.Time  `json:"createdAt"`
	}

	OperationalLearningPlaybook struct {
		Id    uuid.UUID `json:"id"`
		Title string    `json:"title"`
	}

	OperationalLearningSubject struct {
		KnowledgeEntityId       *uuid.UUID `json:"knowledgeEntityId,omitempty"`
		KnowledgeRelationshipId *uuid.UUID `json:"knowledgeRelationshipId,omitempty"`
		Label                   string     `json:"label" doc:"The entity's name, or the relationship's endpoints and predicate"`
	}

	OperationalLearningEvidence struct {
		ObservationKey string    `json:"observationKey"`
		Kind           string    `json:"kind" enum:"provider_read,knowledge_evidence,situation,incident,change_point,watch,normalized_event"`
		ReferenceId    uuid.UUID `json:"referenceId"`
		// SituationReference and IncidentReference are the reference of a situation or incident the evidence names.
		SituationReference *string `json:"situationReference,omitempty"`
		IncidentReference  *string `json:"incidentReference,omitempty"`
		// CitedProviderReadIds and CitedChangePointIds are the reads and changes cited for the observation.
		CitedProviderReadIds []uuid.UUID `json:"citedProviderReadIds"`
		CitedChangePointIds  []uuid.UUID `json:"citedChangePointIds"`
	}

	OperationalLearningSubjectInput struct {
		KnowledgeEntityId       *uuid.UUID `json:"knowledgeEntityId,omitempty"`
		KnowledgeRelationshipId *uuid.UUID `json:"knowledgeRelationshipId,omitempty"`
	}

	OperationalLearningContentAttributes struct {
		Kind                    ol.Kind                           `json:"kind"`
		Body                    string                            `json:"body" minLength:"1" maxLength:"2000"`
		EnvironmentId           *uuid.UUID                        `json:"environmentId,omitempty" doc:"Limits the learning to one environment; absent applies it in every environment"`
		ApplicabilityConditions string                            `json:"applicabilityConditions,omitempty" maxLength:"2000"`
		PlaybookId              *uuid.UUID                        `json:"playbookId,omitempty" doc:"Only a procedure may link a playbook"`
		Subjects                []OperationalLearningSubjectInput `json:"subjects" maxItems:"10"`
	}

	RecalledOperationalLearning struct {
		Learning OperationalLearning         `json:"learning"`
		Match    OperationalLearningMatch    `json:"match"`
		Hazards  []OperationalLearningHazard `json:"hazards" doc:"Tracked hazards of the learning's subject entities"`
	}

	OperationalLearningMatch struct {
		Specificity              string      `json:"specificity" enum:"direct,dependency,text"`
		KnowledgeEntityIds       []uuid.UUID `json:"knowledgeEntityIds"`
		KnowledgeRelationshipIds []uuid.UUID `json:"knowledgeRelationshipIds"`
	}

	OperationalLearningHazard struct {
		Id     uuid.UUID `json:"id"`
		Title  string    `json:"title"`
		Status string    `json:"status"`
	}
)

func OperationalLearningFromEnt(learning *ent.OperationalLearning) OperationalLearning {
	attrs := OperationalLearningAttributes{
		Kind:                    learning.Kind,
		Origin:                  learning.Origin,
		Body:                    learning.Body,
		ApplicabilityConditions: learning.ApplicabilityConditions,
		AuthorUserId:            learning.AuthorUserID,
		Status:                  learning.Status,
		SupersededById:          learning.SupersededByID,
		RetiredAt:               learning.RetiredAt,
		RetiredReason:           learning.RetiredReason,
		ConfirmedAt:             learning.ConfirmedAt,
		ConfirmedByUserId:       learning.ConfirmedByUserID,
		DisputedAt:              learning.DisputedAt,
		LastVerifiedAt:          learning.LastVerifiedAt,
		CorroborationCount:      learning.CorroborationCount,
		Subjects:                make([]OperationalLearningSubject, 0, len(learning.Edges.Subjects)),
		Evidence:                ConvertSlice(learning.Edges.Evidence, operationalLearningEvidenceFromEnt),
		OpenContradictions:      make([]OperationalLearningContradiction, 0),
		CreatedAt:               learning.CreatedAt,
	}
	for _, item := range learning.Edges.ReviewItems {
		review := &OperationalLearningReview{
			Id:               item.ID,
			FlaggedByUserId:  item.FlaggedByUserID,
			FlagRationale:    item.FlagRationale,
			FlagProposedBody: item.FlagProposedBody,
			CreatedAt:        item.CreatedAt,
		}
		if flagger := item.Edges.FlaggedBy; flagger != nil {
			name := cmp.Or(flagger.Name, flagger.Email)
			review.FlaggedByName = &name
		}
		attrs.PendingReview = review
	}
	for _, contradiction := range learning.Edges.Contradictions {
		if learnings.ContradictionOpen(learning.DisputedAt, contradiction.CreatedAt) {
			converted := OperationalLearningContradiction{
				Id:           contradiction.ID,
				Rationale:    contradiction.Rationale,
				ProposedBody: contradiction.ProposedBody,
				EvidenceIds:  contradiction.EvidenceRefs,
				CreatedAt:    contradiction.CreatedAt,
			}
			if run := contradiction.Edges.ExtractionRun; run != nil {
				converted.SourceKind, converted.SourceId = run.SourceKind.String(), run.SourceID
			}
			attrs.OpenContradictions = append(attrs.OpenContradictions, converted)
		}
	}
	if replacement, proposed := learnings.LearningProposedReplacement(learning); proposed {
		attrs.ProposedReplacement = &replacement
	}
	if learning.EnvironmentID != nil {
		environment := Expandable[EnvironmentAttributes]{Id: *learning.EnvironmentID}
		if loaded := learning.Edges.Environment; loaded != nil {
			environmentAttributes := EnvironmentFromEnt(loaded).Attributes
			environment.Attributes = &environmentAttributes
		}
		attrs.Environment = &environment
	}
	if playbook := learning.Edges.Playbook; playbook != nil {
		attrs.Playbook = &OperationalLearningPlaybook{Id: playbook.ID, Title: playbook.Title}
	}
	for _, subject := range learning.Edges.Subjects {
		attrs.Subjects = append(attrs.Subjects, operationalLearningSubjectFromEnt(subject))
	}
	return OperationalLearning{Id: learning.ID, Attributes: attrs}
}

func operationalLearningSubjectFromEnt(subject *ent.OperationalLearningSubject) OperationalLearningSubject {
	converted := OperationalLearningSubject{
		KnowledgeEntityId:       subject.KnowledgeEntityID,
		KnowledgeRelationshipId: subject.KnowledgeRelationshipID,
	}
	if entity := subject.Edges.KnowledgeEntity; entity != nil {
		converted.Label = entity.State.DisplayName
	}
	if relationship := subject.Edges.KnowledgeRelationship; relationship != nil {
		source, target := relationship.Edges.SourceEntity, relationship.Edges.TargetEntity
		if source != nil && target != nil {
			converted.Label = source.State.DisplayName + " " + relationship.Predicate.String() + " " + target.State.DisplayName
		} else {
			converted.Label = relationship.Predicate.String()
		}
	}
	return converted
}

func operationalLearningEvidenceFromEnt(evidence *ent.OperationalLearningEvidence) OperationalLearningEvidence {
	converted := OperationalLearningEvidence{
		ObservationKey:       evidence.ObservationKey,
		CitedProviderReadIds: append([]uuid.UUID{}, evidence.CitedProviderReadIds...),
		CitedChangePointIds:  append([]uuid.UUID{}, evidence.CitedChangePointIds...),
	}
	switch {
	case evidence.ProviderReadID != nil:
		converted.Kind, converted.ReferenceId = "provider_read", *evidence.ProviderReadID
	case evidence.KnowledgeEvidenceID != nil:
		converted.Kind, converted.ReferenceId = "knowledge_evidence", *evidence.KnowledgeEvidenceID
	case evidence.SituationID != nil:
		converted.Kind, converted.ReferenceId = "situation", *evidence.SituationID
		if situation := evidence.Edges.Situation; situation != nil {
			reference := situation.Reference()
			converted.SituationReference = &reference
		}
	case evidence.IncidentID != nil:
		converted.Kind, converted.ReferenceId = "incident", *evidence.IncidentID
		if incident := evidence.Edges.Incident; incident != nil {
			reference := incident.Reference()
			converted.IncidentReference = &reference
		}
	case evidence.ChangePointID != nil:
		converted.Kind, converted.ReferenceId = "change_point", *evidence.ChangePointID
	case evidence.WatchID != nil:
		converted.Kind, converted.ReferenceId = "watch", *evidence.WatchID
	case evidence.NormalizedEventID != nil:
		converted.Kind, converted.ReferenceId = "normalized_event", *evidence.NormalizedEventID
	}
	return converted
}

func RecalledOperationalLearningFromRez(recalled rez.RecalledOperationalLearning) RecalledOperationalLearning {
	match := OperationalLearningMatch{
		Specificity:              "direct",
		KnowledgeEntityIds:       recalled.Match.EntityIDs,
		KnowledgeRelationshipIds: recalled.Match.RelationshipIDs,
	}
	switch {
	case recalled.Match.TextOnly:
		match.Specificity = "text"
	case recalled.Match.Dependency:
		match.Specificity = "dependency"
	}
	hazards := make([]OperationalLearningHazard, len(recalled.Hazards))
	for index, hazard := range recalled.Hazards {
		hazards[index] = OperationalLearningHazard{Id: hazard.ID, Title: hazard.Title, Status: hazard.Status.String()}
	}
	return RecalledOperationalLearning{
		Learning: OperationalLearningFromEnt(recalled.Learning),
		Match:    match,
		Hazards:  hazards,
	}
}

var operationalLearningsTags = []string{"Operational Learnings"}

var ListOperationalLearnings = huma.Operation{
	OperationID: "list-operational-learnings",
	Method:      http.MethodGet,
	Path:        "/operational-learnings",
	Summary:     "List Operational Learnings",
	Description: "Lists the learnings about a knowledge entity or relationship, or extracted from a situation's outcomes, most recently verified first.",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(),
}

type ListOperationalLearningsRequest struct {
	PaginationRequest
	EntityId       uuid.UUID   `query:"entityId" required:"false" doc:"Lists the learnings about the entity"`
	RelationshipId uuid.UUID   `query:"relationshipId" required:"false"`
	SituationId    uuid.UUID   `query:"situationId" required:"false" doc:"Lists the learnings whose evidence is the situation or the watch of one of its outcomes"`
	Status         []ol.Status `query:"status" required:"false" doc:"Lists only learnings in one of the statuses; absent lists every status"`
}
type ListOperationalLearningsResponse PaginatedResponse[OperationalLearning]

var CreateOperationalLearning = huma.Operation{
	OperationID: "create-operational-learning",
	Method:      http.MethodPost,
	Path:        "/operational-learnings",
	Summary:     "Write an Operational Learning",
	Description: "Records a human learning written, and confirmed, by the requesting user.",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(),
}

type CreateOperationalLearningRequest RequestWithBodyAttributes[OperationalLearningContentAttributes]
type CreateOperationalLearningResponse ItemResponse[OperationalLearning]

var GetOperationalLearning = huma.Operation{
	OperationID: "get-operational-learning",
	Method:      http.MethodGet,
	Path:        "/operational-learnings/{id}",
	Summary:     "Get an Operational Learning",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(),
}

type GetOperationalLearningRequest IdRequest
type GetOperationalLearningResponse ItemResponse[OperationalLearning]

var ConfirmOperationalLearning = huma.Operation{
	OperationID: "confirm-operational-learning",
	Method:      http.MethodPost,
	Path:        "/operational-learnings/{id}/confirm",
	Summary:     "Confirm an Operational Learning",
	Description: "Records the requesting user as confirming an active learning still holds, which ends a dispute.",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type ConfirmOperationalLearningRequest IdRequest
type ConfirmOperationalLearningResponse ItemResponse[OperationalLearning]

var SupersedeOperationalLearning = huma.Operation{
	OperationID: "supersede-operational-learning",
	Method:      http.MethodPost,
	Path:        "/operational-learnings/{id}/supersede",
	Summary:     "Supersede an Operational Learning",
	Description: "Replaces an active learning with a new one written by the requesting user. The superseded learning keeps its text, so citations of it still read what was cited.",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type SupersedeOperationalLearningRequest IdRequestWithBody[OperationalLearningContentAttributes]
type SupersedeOperationalLearningResponse ItemResponse[OperationalLearning]

var RetireOperationalLearning = huma.Operation{
	OperationID: "retire-operational-learning",
	Method:      http.MethodPost,
	Path:        "/operational-learnings/{id}/retire",
	Summary:     "Retire an Operational Learning",
	Description: "Stops an active learning from being recalled.",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type RetireOperationalLearningAttributes struct {
	Reason string `json:"reason,omitempty" maxLength:"2000"`
}
type RetireOperationalLearningRequest IdRequestWithBody[RetireOperationalLearningAttributes]
type RetireOperationalLearningResponse ItemResponse[OperationalLearning]

var AcceptProposedOperationalLearning = huma.Operation{
	OperationID: "accept-proposed-operational-learning",
	Method:      http.MethodPost,
	Path:        "/operational-learnings/{id}/accept-proposed",
	Summary:     "Accept an Operational Learning's Proposed Replacement",
	Description: "Supersedes an active learning with the replacement its conflict proposes, confirmed by the requesting user, and resolves its pending review. It refuses, with a conflict, a learning nothing proposed a replacement for, or whose proposal is no longer the text given.",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type AcceptProposedOperationalLearningAttributes struct {
	ProposedBody string `json:"proposedBody" doc:"The proposedReplacement the person was shown"`
}
type AcceptProposedOperationalLearningRequest IdRequestWithBody[AcceptProposedOperationalLearningAttributes]
type AcceptProposedOperationalLearningResponse ItemResponse[OperationalLearning]

var FlagOperationalLearning = huma.Operation{
	OperationID: "flag-operational-learning",
	Method:      http.MethodPost,
	Path:        "/operational-learnings/{id}/flag",
	Summary:     "Flag an Operational Learning as Wrong or Stale",
	Description: "Disputes an active learning a finding cited, as the requesting user, and puts it in every member's Home until a member resolves it. A learning already flagged keeps its first flag; flagging it again changes nothing.",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(http.StatusConflict),
}

type FlagOperationalLearningAttributes struct {
	Rationale    string `json:"rationale,omitempty" maxLength:"2000" doc:"Why the learning is wrong or stale"`
	ProposedBody string `json:"proposedBody,omitempty" maxLength:"2000" doc:"What the learning should say instead"`
}
type FlagOperationalLearningRequest IdRequestWithBody[FlagOperationalLearningAttributes]
type FlagOperationalLearningResponse ItemResponse[OperationalLearning]

var RecallOperationalMemory = huma.Operation{
	OperationID: "recall-operational-memory",
	Method:      http.MethodPost,
	Path:        "/operational-learnings/recall",
	Summary:     "Recall Operational Memory",
	Description: "Returns the learnings that apply to a scope of entities and relationships, best match first.",
	Tags:        operationalLearningsTags,
	Errors:      ErrorCodes(),
}

type RecallOperationalMemoryAttributes struct {
	KnowledgeEntityIds       []uuid.UUID `json:"knowledgeEntityIds,omitempty"`
	IncludeDependencies      bool        `json:"includeDependencies,omitempty" doc:"Also recalls learnings about the entities the named entities depend on"`
	KnowledgeRelationshipIds []uuid.UUID `json:"knowledgeRelationshipIds,omitempty"`
	EnvironmentId            *uuid.UUID  `json:"environmentId,omitempty" doc:"Keeps the learnings that apply in the environment"`
	Query                    string      `json:"query,omitempty" doc:"Searches the learnings' text; alone it is the scope, otherwise it narrows the scope's matches"`
	Kinds                    []ol.Kind   `json:"kinds,omitempty"`
	IncludeInactive          bool        `json:"includeInactive,omitempty" doc:"Also recalls superseded and retired learnings"`
	Limit                    int         `json:"limit,omitempty" minimum:"0" maximum:"50" doc:"Zero uses the default of 10"`
}
type RecallOperationalMemoryRequest RequestWithBodyAttributes[RecallOperationalMemoryAttributes]
type RecallOperationalMemoryResponse struct {
	Body struct {
		Data []RecalledOperationalLearning `json:"data"`
		Cut  bool                          `json:"cut" doc:"Set when more learnings matched than the limit"`
	}
}
