package ai

import (
	"errors"
	"time"

	"github.com/rezible/rezible/ent/schema/schematypes"
)

type ToolDefinition[I any, O any] struct {
	name        string
	description string
	// notStrict leaves the tool's input schema unenforced by the model provider; the tool validates its own input.
	notStrict bool
}

func (d ToolDefinition[I, O]) Name() string {
	return d.name
}

func (d ToolDefinition[I, O]) Description() string {
	return d.description
}

// Strict reports whether the model provider enforces the tool's input schema.
func (d ToolDefinition[I, O]) Strict() bool {
	return !d.notStrict
}

// NotStrict returns the definition with its input schema unenforced by the model provider. An investigation's
// strict tool schemas together sit at the Anthropic API's grammar size limit, so read_entity,
// read_signal_metric and recall_operational_memory are not strict, and a new investigation tool should not be
// strict either.
func (d ToolDefinition[I, O]) NotStrict() ToolDefinition[I, O] {
	d.notStrict = true
	return d
}

func defineTool[D ToolDefinition[I, O], I any, O any](name, description string) D {
	return D{name: name, description: description}
}

// ErrToolRefused is a tool call refused for a reason the agent can act on, such as a provider read outside its
// window or budget, or a provider that failed. The agent gets the reason as an error result and the turn
// continues.
var ErrToolRefused = errors.New("refused")

// Refusal returns an ErrToolRefused whose text, as the agent reads it, is exactly the reason.
func Refusal(reason string) error {
	return toolRefusal(reason)
}

type toolRefusal string

func (r toolRefusal) Error() string {
	return string(r)
}

func (r toolRefusal) Is(target error) bool {
	return target == ErrToolRefused
}

const (
	// MaxProviderReadsPerTurn is how many provider reads one agent turn may make, across all its attempts.
	MaxProviderReadsPerTurn = 12
	// MaxModelTokensPerTurn is how many model tokens, input and output, one agent turn may use across all its
	// attempts.
	MaxModelTokensPerTurn = 2_000_000
	// MaxProviderReadHighlight is how many items of a read an output may cite, and its highlight keeps.
	MaxProviderReadHighlight = 3
	// MaxCountLogsPoints is the most points a count_logs result returns; the step is chosen for it.
	MaxCountLogsPoints = 60
	// SignalMetricPoints is about how many points each series of a read_signal_metric result has; the step is
	// chosen for it.
	SignalMetricPoints = 60
	// SignalMetricLeadIn is how long before an alert episode first fired a read_signal_metric read starts by
	// default.
	SignalMetricLeadIn = time.Hour
	// ProviderReadLeadIn is how long before a situation opened its investigation may read, for a baseline.
	ProviderReadLeadIn = 24 * time.Hour

	// MaxNextChecks is how many next checks one report may suggest.
	MaxNextChecks = 3
	// MaxNextCheckLength and MaxNextCheckReasonLength bound a next check's text and its reason, in characters.
	MaxNextCheckLength       = 200
	MaxNextCheckReasonLength = 300
)

// ProviderReadRecord describes the read that ran: what the agent and a person see of it.
type ProviderReadRecord struct {
	// DataSource is the provider's data source the read ran on, when it has one.
	DataSource string    `json:"data_source,omitempty"`
	Query      string    `json:"query"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Step       string    `json:"step,omitempty"`
	Limits     []string  `json:"limits"`
	// SourceURL opens the same query and range in the provider.
	SourceURL string `json:"source_url,omitempty"`
	// Series are the labels of the series a metric read returned.
	Series []map[string]string `json:"series,omitempty"`
}

// ProviderReadItem is one citable item a provider read returned. It is also what a read's highlight stores.
type ProviderReadItem = schematypes.ProviderReadItem

type TextToolResult struct {
	Text     string `json:"text"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
	Total    int    `json:"total"`
	HasMore  bool   `json:"has_more"`
}

type (
	ReadEntityArgs struct {
		Ref      string `json:"ref" jsonschema:"description=Opaque entity ref from the introduction or a tool result"`
		Page     int    `json:"page" jsonschema:"description=One-based relationship page number; zero uses the default"`
		PageSize int    `json:"page_size" jsonschema:"description=Relationship page size from 1 to 50; zero uses the default"`
	}
)

var ReadEntityTool = defineTool[ToolDefinition[ReadEntityArgs, *TextToolResult]](
	"read_entity",
	"Read a knowledge entity: its state, linking attributes, aliases, up to 10 active operational learnings about it and one page of its relationships with their latest evidence, newest first. A service counts its deployments (deployments_7d) and a repository its merges into any branch (merged_changes_7d) in the last seven days; list_changes lists them with the evidence to cite.",
).NotStrict()

// MaxRecalledLearnings is the most learnings read_entity lists, and recall_operational_memory returns.
const MaxRecalledLearnings = 10

type (
	RecallOperationalMemoryArgs struct {
		Entities            []string `json:"entities,omitempty" jsonschema:"description=Entity refs whose learnings to recall"`
		IncludeDependencies bool     `json:"include_dependencies,omitempty" jsonschema:"description=Also recall learnings about the entities these entities directly depend on"`
		Relationships       []string `json:"relationships,omitempty" jsonschema:"description=Relationship refs whose learnings to recall"`
		Environment         string   `json:"environment,omitempty" jsonschema:"description=Optional environment ref\\, such as the situation's; keeps the learnings that apply in it\\, its own first"`
		Query               string   `json:"query,omitempty" jsonschema:"description=Optional words to search the learnings' text for; alone it is the scope\\, otherwise it narrows it"`
		Limit               int      `json:"limit,omitempty" jsonschema:"description=Learnings to return from 1 to 10; zero uses 10"`
	}
)

var RecallOperationalMemoryTool = defineTool[ToolDefinition[RecallOperationalMemoryArgs, *TextToolResult]](
	"recall_operational_memory",
	"Recall the organization's operational learnings (caveats, failure patterns, verified resolutions, expected behaviour, procedures and notes) about entities or relationships, or matching words, best match first, with their origin, confirmation, applicability, linked playbook or hazard and evidence. Cite a learning you rely on by its ref in evidence_refs. Confirmed means a person endorsed it; disputed ones may no longer hold. Reads Rezible's data; it is not a provider read.",
).NotStrict()

type (
	ListEntityEvidenceArgs struct {
		Ref      string `json:"ref" jsonschema:"description=Opaque entity ref"`
		Start    string `json:"start,omitempty" jsonschema:"description=Optional RFC 3339 earliest effective time"`
		End      string `json:"end,omitempty" jsonschema:"description=Optional RFC 3339 latest effective time"`
		Page     int    `json:"page" jsonschema:"description=One-based page number; zero uses the default"`
		PageSize int    `json:"page_size" jsonschema:"description=Page size from 1 to 50; zero uses the default"`
	}
)

var ListEntityEvidenceTool = defineTool[ToolDefinition[ListEntityEvidenceArgs, *TextToolResult]](
	"list_entity_evidence",
	"List what Rezible has recorded about an entity and its relationships, one line per subject, assertion and source with a count, newest first.",
)

type (
	ReadEvidenceArgs struct {
		Ref string `json:"ref" jsonschema:"description=Opaque knowledge-evidence ref"`
	}
)

var ReadEvidenceTool = defineTool[ToolDefinition[ReadEvidenceArgs, *TextToolResult]](
	"read_evidence",
	"Read one piece of knowledge evidence: its subject, its source and the state it stated. Its ref is what publications cite.",
)

type (
	PublishInvestigationReportToolInput struct {
		Text         string                   `json:"text"`
		Summary      string                   `json:"summary" jsonschema:"description=One or two plain sentences stating the current conclusion and how certain it is; no Markdown; at most 400 characters"`
		EvidenceRefs []string                 `json:"evidence_refs" jsonschema:"description=Knowledge-evidence, provider read and operational learning refs cited by this report; may be empty"`
		NextChecks   []InvestigationNextCheck `json:"next_checks" jsonschema:"description=Up to 3 things a responder can look at next\\, most useful first: what Rezible could not read or did not settle. Empty only when nothing is left to check."`
	}

	InvestigationNextCheck struct {
		Check  string `json:"check" jsonschema:"description=Something a responder can look at that Rezible could not read or did not settle; at most 200 characters"`
		Reason string `json:"reason" jsonschema:"description=Why it is worth checking; at most 300 characters"`
	}

	InvestigationReportToolResult struct {
		VersionRef   string                   `json:"version_ref"`
		Text         string                   `json:"text"`
		Summary      string                   `json:"summary"`
		EvidenceRefs []string                 `json:"evidence_refs"`
		NextChecks   []InvestigationNextCheck `json:"next_checks,omitempty"`
		TurnStatus   string                   `json:"turn_status"`
		Provisional  bool                     `json:"provisional"`
		CreatedAt    time.Time                `json:"created_at"`
	}
)

var PublishInvestigationReportTool = defineTool[ToolDefinition[PublishInvestigationReportToolInput, *InvestigationReportToolResult]](
	"publish_investigation_report",
	"Publish an investigation report. text is Markdown. summary is one or two plain sentences stating the current conclusion and its certainty. Cite the knowledge-evidence and provider read refs behind its claims; with no evidence, say so in summary. next_checks are up to 3 checks for a responder, each with why.",
)

type (
	PublishInvestigationFindingToolInput struct {
		Key               string                               `json:"key"`
		Title             string                               `json:"title"`
		Body              string                               `json:"body"`
		EvidenceRefs      []string                             `json:"evidence_refs" jsonschema:"description=Knowledge-evidence, provider read and operational learning refs cited by this finding; may be empty"`
		FindingReferences []InvestigationFindingReferenceInput `json:"finding_references,omitempty"`
	}

	InvestigationFindingVersionToolResult struct {
		VersionRef               string                          `json:"version_ref"`
		Key                      string                          `json:"key,omitempty"`
		IsAnswer                 bool                            `json:"is_answer"`
		Title                    string                          `json:"title"`
		Body                     string                          `json:"body"`
		EvidenceRefs             []string                        `json:"evidence_refs"`
		FindingReferences        []InvestigationFindingReference `json:"finding_references"`
		InvalidatedByVersionRefs []string                        `json:"invalidated_by_version_refs"`
		TurnStatus               string                          `json:"turn_status"`
		Provisional              bool                            `json:"provisional"`
		CreatedAt                time.Time                       `json:"created_at"`
	}

	InvestigationFindingReferenceInput struct {
		VersionRef string `json:"version_ref" jsonschema:"description=Exact finding-version ref returned by a tool"`
		Relation   string `json:"relation" jsonschema:"description=How the finding version relates,enum=supports,enum=contradicts,enum=invalidates"`
	}

	InvestigationFindingReference struct {
		VersionRef string `json:"version_ref"`
		Relation   string `json:"relation"`
	}
)

var PublishInvestigationFindingTool = defineTool[ToolDefinition[PublishInvestigationFindingToolInput, *InvestigationFindingVersionToolResult]](
	"publish_investigation_finding",
	"Publish or revise a finding. Cite knowledge-evidence and provider read refs and link exact finding versions when needed.",
)

type (
	PublishInvestigationAnswerToolInput struct {
		Title             string                               `json:"title"`
		Body              string                               `json:"body"`
		EvidenceRefs      []string                             `json:"evidence_refs" jsonschema:"description=Knowledge-evidence, provider read and operational learning refs cited by this answer; may be empty"`
		FindingReferences []InvestigationFindingReferenceInput `json:"finding_references,omitempty"`
	}
)

var PublishInvestigationAnswerTool = defineTool[ToolDefinition[PublishInvestigationAnswerToolInput, *InvestigationFindingVersionToolResult]](
	"publish_investigation_answer",
	"Publish an answer linked to the question assigned to this turn. Cite knowledge-evidence and provider read refs and link exact finding versions when needed.",
)

type (
	PublishInvestigationHypothesisToolInput struct {
		Key           string   `json:"key"`
		Title         string   `json:"title"`
		Justification string   `json:"justification"`
		Status        string   `json:"status" jsonschema:"enum=open,enum=supported,enum=disproven,enum=inconclusive"`
		EvidenceRefs  []string `json:"evidence_refs" jsonschema:"description=Knowledge-evidence, provider read and operational learning refs cited by this hypothesis; may be empty"`
	}

	InvestigationHypothesisVersionToolResult struct {
		VersionRef    string    `json:"version_ref"`
		Key           string    `json:"key"`
		Title         string    `json:"title"`
		Justification string    `json:"justification"`
		Status        string    `json:"status"`
		EvidenceRefs  []string  `json:"evidence_refs"`
		TurnStatus    string    `json:"turn_status"`
		Provisional   bool      `json:"provisional"`
		CreatedAt     time.Time `json:"created_at"`
	}
)

var PublishInvestigationHypothesisTool = defineTool[ToolDefinition[PublishInvestigationHypothesisToolInput, *InvestigationHypothesisVersionToolResult]](
	"publish_investigation_hypothesis",
	"Publish or revise a hypothesis with status open, supported, disproven, or inconclusive and optional knowledge-evidence and provider read citations.",
)

type (
	ReadInvestigationOutputToolInput struct {
		VersionRef string `json:"version_ref" jsonschema:"description=Exact report\\, finding or hypothesis version ref"`
	}

	// InvestigationOutputToolResult sets the output named by Kind: report, finding or hypothesis.
	InvestigationOutputToolResult struct {
		Kind       string                                    `json:"kind"`
		Report     *InvestigationReportToolResult            `json:"report,omitempty"`
		Finding    *InvestigationFindingVersionToolResult    `json:"finding,omitempty"`
		Hypothesis *InvestigationHypothesisVersionToolResult `json:"hypothesis,omitempty"`
	}
)

var ReadInvestigationOutputTool = defineTool[ToolDefinition[ReadInvestigationOutputToolInput, *InvestigationOutputToolResult]](
	"read_investigation_output",
	"Read one exact report, finding or hypothesis version of this investigation, including historical or failed-turn output.",
)

type (
	ListServicesArgs struct {
		Name     string `json:"name,omitempty" jsonschema:"description=Optional text the service name must contain\\, compared after normalizing case and separators\\, for example a name from a log line; empty lists every service"`
		Page     int    `json:"page" jsonschema:"description=One-based page number; zero uses the default"`
		PageSize int    `json:"page_size" jsonschema:"description=Page size from 1 to 50; zero uses the default"`
	}
)

var ListServicesTool = defineTool[ToolDefinition[ListServicesArgs, *TextToolResult]](
	"list_services",
	"List the organization's services with their refs for other tools, optionally only those whose name contains some text. Use it to see which services exist.",
)

type (
	ListChangesArgs struct {
		Service     string   `json:"service" jsonschema:"description=A service's ref from the introduction or a tool result\\, or its name\\, for example one named in a log line\\, matched like list_services and required to match one service"`
		Start       string   `json:"start" jsonschema:"description=RFC 3339 start of the window; at most 7 days before end"`
		End         string   `json:"end" jsonschema:"description=RFC 3339 end of the window"`
		Environment string   `json:"environment,omitempty" jsonschema:"description=Optional environment ref\\, such as the situation's; deployments in it are listed first\\, closest to segments first\\, then those in other environments. Empty lists every deployment"`
		Segments    []string `json:"segments,omitempty" jsonschema:"description=Optional segment refs in the environment to compare with\\, such as those the service was observed in; an empty string is one not stated. Empty compares as not stated"`
	}
)

var ListChangesTool = defineTool[ToolDefinition[ListChangesArgs, *TextToolResult]](
	"list_changes",
	"List a service's deployments in a window, most recent first, with each one's environment and segment, the repository pull requests linked to it and how (compare_range: PR in the deployed commit range, exact_sha: deployed merge commit, window_fallback: merged into the default branch since the previous deployment). Given an environment and optional segments, each deployment's relation to them: same, may_overlap (only one side states a segment, or one contains the other, so not confirmed), other_segment or different (another environment). Reads Rezible's data; it is not a provider read.",
)

type (
	SearchLogsArgs struct {
		Service  string `json:"service" jsonschema:"description=A service's ref from the introduction or a tool result\\, or its name\\, for example one named in a log line\\, matched like list_services and required to match one service"`
		Start    string `json:"start" jsonschema:"description=RFC 3339 start; within the provider read window and at most 6 hours before end"`
		End      string `json:"end" jsonschema:"description=RFC 3339 end; within the provider read window"`
		Contains string `json:"contains,omitempty" jsonschema:"description=Optional literal text each line must contain"`
		Limit    int    `json:"limit,omitempty" jsonschema:"description=Lines to return from 1 to 200; zero uses 50"`
	}

	SearchLogsToolResult struct {
		ProviderReadRef string `json:"provider_read_ref"`
		ServiceRef      string `json:"service_ref"`
		// ServiceName is the name the service's logs were read by.
		ServiceName string `json:"service_name"`
		// Labels are the labels every returned line carries with the same value.
		Labels map[string]string `json:"labels,omitempty"`
		// Items are the lines, newest first, lines identical or differing only in identifiers grouped into one.
		Items []ProviderReadItem `json:"items"`
		// Limits are the read's limits that applied, such as a truncated result.
		Limits          []string `json:"limits,omitempty"`
		Note            string   `json:"note,omitempty"`
		BudgetRemaining int      `json:"budget_remaining"`
	}
)

var SearchLogsTool = defineTool[ToolDefinition[SearchLogsArgs, *SearchLogsToolResult]](
	"search_logs",
	"Provider read: search a service's log lines, newest first, optionally only those containing some text; any service can be read, by ref or by name. Counts against the turn's provider read budget; cite its provider_read_ref, or up to three of its items as <provider_read_ref>#<item ref>.",
)

type (
	CountLogsArgs struct {
		Service  string `json:"service" jsonschema:"description=A service's ref from the introduction or a tool result\\, or its name\\, for example one named in a log line\\, matched like list_services and required to match one service"`
		Start    string `json:"start" jsonschema:"description=RFC 3339 start; within the provider read window and at most 6 hours before end"`
		End      string `json:"end" jsonschema:"description=RFC 3339 end; within the provider read window"`
		Contains string `json:"contains,omitempty" jsonschema:"description=Optional literal text each counted line must contain"`
	}

	CountLogsToolResult struct {
		ProviderReadRef string `json:"provider_read_ref"`
		ServiceRef      string `json:"service_ref"`
		ServiceName     string `json:"service_name"`
		// Items are the counted points, each with its value.
		Items []ProviderReadItem `json:"items"`
		// Limits are the read's limits that applied, such as a raised step.
		Limits          []string `json:"limits,omitempty"`
		Note            string   `json:"note,omitempty"`
		BudgetRemaining int      `json:"budget_remaining"`
	}
)

var CountLogsTool = defineTool[ToolDefinition[CountLogsArgs, *CountLogsToolResult]](
	"count_logs",
	"Provider read: count a service's log lines over time, optionally only those containing some text; any service can be read, by ref or by name. The step is chosen for the range. Counts against the turn's provider read budget; cite its provider_read_ref, or up to three of its items as <provider_read_ref>#<item ref>.",
)

type (
	ReadSignalMetricArgs struct {
		Signal string `json:"signal" jsonschema:"description=The ref of one of the situation's alerts: an observation ref from the introduction\\, or the ref of an alert entity the situation observes"`
		Start  string `json:"start,omitempty" jsonschema:"description=Optional RFC 3339 start; within the provider read window and at most 6 hours before end; omitted starts 1 hour before the alert first fired"`
		End    string `json:"end,omitempty" jsonschema:"description=Optional RFC 3339 end; within the provider read window; omitted ends when the alert ended\\, or now"`
	}

	ReadSignalMetricToolResult struct {
		ProviderReadRef string `json:"provider_read_ref"`
		SignalRef       string `json:"signal_ref"`
		// Expression is the alert's expression, run exactly as its source stated it.
		Expression string `json:"expression"`
		// DataSource is the data source it ran on, and ExpressionOrigin where the alert's source stated it.
		DataSource       string    `json:"data_source"`
		ExpressionOrigin string    `json:"expression_origin"`
		Start            time.Time `json:"start"`
		End              time.Time `json:"end"`
		Step             string    `json:"step"`
		// Series are the expression's series, those matching a firing instance of the alert first.
		Series []SignalMetricSeries `json:"series"`
		// Limits are the read's limits that applied, such as a cut range or dropped series.
		Limits []string `json:"limits,omitempty"`
		Note   string   `json:"note,omitempty"`
		// Reading says how to read the values.
		Reading         string `json:"reading"`
		BudgetRemaining int    `json:"budget_remaining"`
	}

	SignalMetricSeries struct {
		Labels map[string]string `json:"labels"`
		// Items are the series' points, oldest first, each ref <series>.<point>.
		Items []ProviderReadItem `json:"items"`
	}
)

// SignalMetricReading is what every read_signal_metric result says about its values.
const SignalMetricReading = "This is the alert's own expression. A missing point means it returned no value at that time: the condition was not met, or data was missing. The read cannot tell which. An expression that compares with `bool` returns 0 or 1 instead."

var ReadSignalMetricTool = defineTool[ToolDefinition[ReadSignalMetricArgs, *ReadSignalMetricToolResult]](
	"read_signal_metric",
	"Provider read: run the expression of one of the situation's alerts over a range and return its values, to see whether the problem is getting worse, holding steady or recovering. It takes no query: it runs the alert's own expression, exactly as its source stated it. Counts against the turn's provider read budget; cite its provider_read_ref, or up to three of its points as <provider_read_ref>#<item ref>.",
).NotStrict()

type (
	RecordLearningDecisionsArgs struct {
		Decisions []LearningDecisionInput `json:"decisions" jsonschema:"description=Every decision of this extraction; empty when the evidence teaches nothing new"`
	}

	LearningDecisionInput struct {
		Action                  string   `json:"action" jsonschema:"enum=new,enum=reinforce,enum=contradict"`
		TargetLearning          string   `json:"target_learning,omitempty" jsonschema:"description=The existing learning's ref; for reinforce and contradict"`
		Kind                    string   `json:"kind,omitempty" jsonschema:"description=For new: caveat\\, failure_pattern\\, verified_resolution\\, expected_behavior\\, procedure or note"`
		Origin                  string   `json:"origin,omitempty" jsonschema:"description=For new: observed or inferred"`
		Body                    string   `json:"body,omitempty" jsonschema:"description=For new: the learning\\, at most 2000 characters"`
		ApplicabilityConditions string   `json:"applies_when,omitempty" jsonschema:"description=For new: when the learning applies"`
		Subjects                []string `json:"subjects,omitempty" jsonschema:"description=For new: 1 to 10 entity refs from the evidence"`
		EvidenceRefs            []string `json:"evidence_refs,omitempty" jsonschema:"description=Refs of the provider reads\\, situations or changes the decision rests on"`
		Rationale               string   `json:"rationale,omitempty" jsonschema:"description=For contradict: why the evidence goes against the learning"`
		ProposedBody            string   `json:"proposed_body,omitempty" jsonschema:"description=For contradict: optionally\\, what the learning should say instead"`
	}
)

var RecordLearningDecisionsTool = defineTool[ToolDefinition[RecordLearningDecisionsArgs, *TextToolResult]](
	"record_learning_decisions",
	"Record every decision of this extraction at once. Rezible validates them together: an invalid decision rejects the call with the reason, and nothing is recorded until every decision is valid.",
).NotStrict()
