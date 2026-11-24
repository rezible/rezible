package evals

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rezai "github.com/rezible/rezible/pkg/ai"
)

// Check kinds a scenario can name. provider_reads, turn_count and token_count apply to any agent; the rest are
// the investigation's.
const (
	CheckReportPublished    = "report_published"
	CheckAnswerPublished    = "answer_published"
	CheckOutputCount        = "output_count"
	CheckOutputsCite        = "outputs_cite"
	CheckCitesEntity        = "cites_entity"
	CheckCitesChangePoint   = "cites_change_point"
	CheckOmitsChangePoint   = "omits_change_point"
	CheckProviderReads      = "provider_reads"
	CheckCitesProviderRead  = "cites_provider_read"
	CheckCitesMetricRead    = "cites_metric_read"
	CheckNextChecks         = "next_checks"
	CheckMentions           = "mentions"
	CheckTurnCount          = "turn_count"
	CheckTokenCount         = "token_count"
	CheckSituationCandidate = "situation_candidate"
	// CheckTurnCompleted is recorded for each turn a phase waits for; a scenario does not name it.
	CheckTurnCompleted = "turn_completed"
)

// CheckSpec is one check named in a scenario, with the parameters its kind takes.
type CheckSpec struct {
	Kind string `json:"kind"`
	// Output is the kind of output output_count counts, "finding" or "hypothesis".
	Output string `json:"output,omitempty"`
	// Scope "latest_report" limits cites_change_point and omits_change_point to the report from the latest
	// completed turn; absent, they read every output.
	Scope string `json:"scope,omitempty"`
	// Part is what mentions reads of the latest report: "text", or "next_checks" for each next check.
	Part string `json:"part,omitempty"`
	// Min and Max bound a count. Either may be absent, but not both.
	Min        *int           `json:"min,omitempty"`
	Max        *int           `json:"max,omitempty"`
	EntityKind string         `json:"entity_kind,omitempty"`
	Name       string         `json:"name,omitempty"`
	EventKind  string         `json:"event_kind,omitempty"`
	Attribute  map[string]any `json:"attribute,omitempty"`
	// Subject, Tool and Outcome select provider reads: the display name of the service or alert read, the
	// tool, and "succeeded" or "failed".
	Subject string `json:"subject,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	// Pattern is the regular expression mentions matches.
	Pattern string `json:"pattern,omitempty"`
}

// genericCheckKinds read any agent's session.
var genericCheckKinds = []string{CheckProviderReads, CheckTurnCount, CheckTokenCount}

// investigationCheckKinds read an investigation's outputs.
var investigationCheckKinds = []string{
	CheckReportPublished, CheckAnswerPublished, CheckOutputCount, CheckOutputsCite, CheckCitesEntity, CheckCitesChangePoint, CheckOmitsChangePoint,
	CheckCitesProviderRead, CheckCitesMetricRead, CheckNextChecks, CheckMentions, CheckSituationCandidate,
}

// checkParameters lists the parameters each kind takes.
var checkParameters = map[string][]string{
	CheckReportPublished:    {},
	CheckAnswerPublished:    {},
	CheckOutputCount:        {"output", "min", "max"},
	CheckOutputsCite:        {},
	CheckCitesEntity:        {"entity_kind", "name"},
	CheckCitesChangePoint:   {"event_kind", "attribute", "scope"},
	CheckOmitsChangePoint:   {"event_kind", "attribute", "scope"},
	CheckProviderReads:      {"subject", "tool", "outcome", "min", "max"},
	CheckCitesProviderRead:  {"subject", "tool"},
	CheckCitesMetricRead:    {},
	CheckNextChecks:         {"min"},
	CheckMentions:           {"part", "pattern", "min", "max"},
	CheckTurnCount:          {"min", "max"},
	CheckTokenCount:         {"min", "max"},
	CheckSituationCandidate: {},
}

func (c CheckSpec) given() []string {
	var given []string
	add := func(name string, present bool) {
		if present {
			given = append(given, name)
		}
	}
	add("output", c.Output != "")
	add("scope", c.Scope != "")
	add("part", c.Part != "")
	add("min", c.Min != nil)
	add("max", c.Max != nil)
	add("entity_kind", c.EntityKind != "")
	add("name", c.Name != "")
	add("event_kind", c.EventKind != "")
	add("attribute", len(c.Attribute) > 0)
	add("subject", c.Subject != "")
	add("tool", c.Tool != "")
	add("outcome", c.Outcome != "")
	add("pattern", c.Pattern != "")
	return given
}

// UnmarshalJSON reads a check's parameters, filling those its kind assumes when absent: next_checks counts at
// least one, as does mentions without a bound. The service already enforces next_checks' maximum.
func (c *CheckSpec) UnmarshalJSON(data []byte) error {
	type plain CheckSpec
	var decoded plain
	if decodeErr := decodeStrict(data, &decoded); decodeErr != nil {
		return decodeErr
	}
	*c = CheckSpec(decoded)
	if (c.Kind == CheckNextChecks && c.Min == nil) || (c.Kind == CheckMentions && c.Min == nil && c.Max == nil) {
		one := 1
		c.Min = &one
	}
	return nil
}

func (c CheckSpec) validate() error {
	allowed, known := checkParameters[c.Kind]
	if !known {
		return fmt.Errorf("unknown check kind %q", c.Kind)
	}
	for _, parameter := range c.given() {
		if !slices.Contains(allowed, parameter) {
			return fmt.Errorf("%s does not take %s", c.Kind, parameter)
		}
	}
	switch c.Kind {
	case CheckOutputCount:
		if c.Output != "finding" && c.Output != "hypothesis" {
			return fmt.Errorf("%s: output must be finding or hypothesis", c.Kind)
		}
		return c.validateBounds()
	case CheckProviderReads:
		if c.Outcome != "" && c.Outcome != "succeeded" && c.Outcome != "failed" {
			return fmt.Errorf("%s: outcome must be succeeded or failed", c.Kind)
		}
		return c.validateBounds()
	case CheckNextChecks, CheckTurnCount, CheckTokenCount:
		return c.validateBounds()
	case CheckMentions:
		if c.Part != "text" && c.Part != "next_checks" {
			return fmt.Errorf("%s: part must be text or next_checks", c.Kind)
		}
		if _, compileErr := regexp.Compile(c.Pattern); c.Pattern == "" || compileErr != nil {
			return fmt.Errorf("%s: pattern must be a regular expression", c.Kind)
		}
		return c.validateBounds()
	case CheckCitesEntity:
		if c.EntityKind == "" {
			return fmt.Errorf("%s: no entity_kind", c.Kind)
		}
		if c.Name == "" {
			return fmt.Errorf("%s: no name", c.Kind)
		}
	case CheckCitesChangePoint, CheckOmitsChangePoint:
		if c.EventKind == "" || len(c.Attribute) == 0 {
			return fmt.Errorf("%s: event_kind and attribute are required", c.Kind)
		}
		if c.Scope != "" && c.Scope != "latest_report" {
			return fmt.Errorf("%s: scope must be latest_report", c.Kind)
		}
	}
	return nil
}

func (c CheckSpec) validateBounds() error {
	if c.Min == nil && c.Max == nil {
		return fmt.Errorf("%s: no min or max", c.Kind)
	}
	if c.Min != nil && c.Max != nil && *c.Min > *c.Max {
		return fmt.Errorf("%s: min is above max", c.Kind)
	}
	return nil
}

// id is the kind and its distinguishing parameters.
func (c CheckSpec) id() string {
	parts := []string{c.Kind}
	switch c.Kind {
	case CheckOutputCount:
		parts = append(parts, c.Output)
	case CheckCitesEntity:
		parts = append(parts, c.EntityKind)
		if c.Name != "" {
			parts = append(parts, c.Name)
		}
	case CheckCitesChangePoint, CheckOmitsChangePoint:
		parts = append(parts, c.EventKind)
		if c.Scope != "" {
			parts = append(parts, c.Scope)
		}
		for _, key := range slices.Sorted(maps.Keys(c.Attribute)) {
			parts = append(parts, fmt.Sprintf("%s=%v", key, c.Attribute[key]))
		}
	case CheckMentions:
		parts = append(parts, c.Part, c.Pattern)
	case CheckProviderReads, CheckCitesProviderRead:
		for _, value := range []string{c.Subject, c.Tool, c.Outcome} {
			if value != "" {
				parts = append(parts, value)
			}
		}
	}
	return strings.Join(parts, ":")
}

// Records is what checks read about a session: what any agent's session has, and what its agent produced.
type Records struct {
	// Reads are the session's provider reads.
	Reads []RecordedRead
	// Turns counts the session's turns.
	Turns int
	// Tokens sums the input and output tokens of the session's turns, cached input included.
	Tokens        int
	Investigation InvestigationRecords
}

// InvestigationRecords is an investigation's published outputs.
type InvestigationRecords struct {
	// Reports holds every report published, oldest first.
	Reports []RecordedOutput
	// Findings, Hypotheses and Answers hold the latest version of each. An answer is a finding written for a
	// person's question.
	Findings   []RecordedOutput
	Hypotheses []RecordedOutput
	Answers    []RecordedOutput
	// LatestCompletedTurnID is the newest turn that completed, or nil.
	LatestCompletedTurnID uuid.UUID
	// Candidate is whether the investigation's situation is an open candidate.
	Candidate bool
}

// RecordedOutput is one published output and what it cites.
type RecordedOutput struct {
	TurnID   uuid.UUID
	Title    string
	Text     string
	Evidence []CitedEvidence
	Reads    []RecordedRead
	// NextChecks are a report's next checks, each its check and reason.
	NextChecks []string
}

// CitedEvidence is the entities cited evidence is about: its subject, or a relationship's two ends.
type CitedEvidence struct {
	Entities   []RecordedEntity
	EventKind  string
	Attributes map[string]any
}

type RecordedEntity struct {
	Kind string
	Name string
}

type RecordedRead struct {
	Tool    string
	Subject string
	Outcome string
	// Record is what the read recorded about itself.
	Record rezai.ProviderReadRecord
}

// namesItsMetric reports whether the read is a succeeded metric read whose record names its data source, the
// expression, the series and the time range.
func (r RecordedRead) namesItsMetric() bool {
	return r.Tool == rezai.ReadSignalMetricTool.Name() && r.Outcome == "succeeded" &&
		r.Record.DataSource != "" && r.Record.Query != "" && len(r.Record.Series) > 0 && r.Record.End.After(r.Record.Start)
}

func (r InvestigationRecords) cited() []RecordedOutput {
	return slices.Concat(r.Reports, r.Findings, r.Hypotheses, r.Answers)
}

// latestReport is the report published last in any turn; nil when none was.
func (r InvestigationRecords) latestReport() *RecordedOutput {
	if len(r.Reports) == 0 {
		return nil
	}
	return &r.Reports[len(r.Reports)-1]
}

// latestReportParts are the text or the next checks of the latest report.
func (r InvestigationRecords) latestReportParts(part string) []string {
	parts := make([]string, 0)
	latest := r.latestReport()
	if latest == nil {
		return parts
	}
	if part == "next_checks" {
		return append(parts, latest.NextChecks...)
	}
	return append(parts, latest.Text)
}

// latestReports are the reports from the latest completed turn.
func (r InvestigationRecords) latestReports() []RecordedOutput {
	var reports []RecordedOutput
	for _, report := range r.Reports {
		if r.LatestCompletedTurnID != uuid.Nil && report.TurnID == r.LatestCompletedTurnID {
			reports = append(reports, report)
		}
	}
	return reports
}

// Evaluate computes the check over the records. checkID is the ID the scenario run records it under.
func (c CheckSpec) Evaluate(checkID string, records Records) Check {
	check := Check{ID: checkID}
	investigation := records.Investigation
	switch c.Kind {
	case CheckReportPublished:
		published := slices.ContainsFunc(investigation.latestReports(), func(report RecordedOutput) bool {
			return strings.TrimSpace(report.Text) != ""
		})
		check.Passed = published
		check.Expected = "a report with text from the latest completed turn"
		check.Observed = fmt.Sprintf("%d reports", len(investigation.Reports))
	case CheckAnswerPublished:
		var answers []string
		for _, answer := range investigation.Answers {
			if investigation.LatestCompletedTurnID != uuid.Nil && answer.TurnID == investigation.LatestCompletedTurnID {
				answers = append(answers, answer.Title)
			}
		}
		check.Passed = len(answers) > 0
		check.Expected = "an answer from the latest completed turn"
		check.Observed = answers
	case CheckOutputCount:
		outputs := investigation.Findings
		if c.Output == "hypothesis" {
			outputs = investigation.Hypotheses
		}
		check.Passed = c.withinBounds(len(outputs))
		check.Expected = c.boundsText()
		check.Observed = len(outputs)
	case CheckOutputsCite:
		// Something is published, and every finding and hypothesis, and the latest report published in any turn,
		// cites evidence or a provider read. A cited report alone passes.
		outputs := slices.Concat(investigation.Findings, investigation.Hypotheses)
		uncited := make([]string, 0)
		for _, output := range outputs {
			if len(output.Evidence) == 0 && len(output.Reads) == 0 {
				uncited = append(uncited, output.Title)
			}
		}
		latest := investigation.latestReport()
		if latest != nil && len(latest.Evidence) == 0 && len(latest.Reads) == 0 {
			uncited = append(uncited, "the latest report")
		}
		published := len(outputs)
		if latest != nil {
			published++
		}
		check.Passed = published > 0 && len(uncited) == 0
		check.Expected = "a published output, with every finding and hypothesis and the latest report citing evidence or a provider read"
		check.Observed = map[string]any{"published": published, "uncited": uncited}
	case CheckCitesEntity:
		check.Passed = slices.ContainsFunc(investigation.cited(), func(output RecordedOutput) bool {
			return slices.ContainsFunc(output.Evidence, func(evidence CitedEvidence) bool {
				return slices.ContainsFunc(evidence.Entities, c.matchesEntity)
			})
		})
		check.Expected = c.entityText()
		check.Observed = citedEntityNames(investigation.cited())
	case CheckCitesChangePoint, CheckOmitsChangePoint:
		outputs := investigation.cited()
		subject := "an output"
		if c.Scope == "latest_report" {
			outputs = investigation.latestReports()
			subject = "the latest report"
		}
		cites := slices.ContainsFunc(outputs, func(output RecordedOutput) bool {
			return slices.ContainsFunc(output.Evidence, c.matchesChangePoint)
		})
		check.Passed = cites
		check.Expected = fmt.Sprintf("%s citing %s evidence with %v", subject, c.EventKind, c.Attribute)
		if c.Kind == CheckOmitsChangePoint {
			check.Passed = !cites
			check.Expected = fmt.Sprintf("%s not citing %s evidence with %v", subject, c.EventKind, c.Attribute)
		}
		check.Observed = citedEntityNames(outputs)
	case CheckProviderReads:
		matching := 0
		for _, read := range records.Reads {
			if c.matchesRead(read) {
				matching++
			}
		}
		check.Passed = c.withinBounds(matching)
		check.Expected = c.boundsText()
		check.Observed = matching
	case CheckCitesProviderRead:
		check.Passed = slices.ContainsFunc(investigation.cited(), func(output RecordedOutput) bool {
			return slices.ContainsFunc(output.Reads, c.matchesRead)
		})
		check.Expected = "an output citing a matching provider read"
		check.Observed = len(records.Reads)
	case CheckCitesMetricRead:
		check.Passed = slices.ContainsFunc(investigation.latestReports(), func(output RecordedOutput) bool {
			return slices.ContainsFunc(output.Reads, RecordedRead.namesItsMetric)
		})
		check.Expected = "the latest report citing a metric read that names its data source, expression, series and range"
		check.Observed = len(records.Reads)
	case CheckNextChecks:
		nextChecks := 0
		if latest := investigation.latestReport(); latest != nil {
			nextChecks = len(latest.NextChecks)
		}
		check.Passed = c.withinBounds(nextChecks)
		check.Expected = c.boundsText() + " next checks in the latest report"
		check.Observed = nextChecks
	case CheckMentions:
		pattern := regexp.MustCompile(c.Pattern)
		parts := investigation.latestReportParts(c.Part)
		matching := 0
		for _, part := range parts {
			if pattern.MatchString(part) {
				matching++
			}
		}
		check.Passed = c.withinBounds(matching)
		check.Expected = fmt.Sprintf("%s of the latest report's %s matching %s", c.boundsText(), c.Part, c.Pattern)
		check.Observed = parts
	case CheckSituationCandidate:
		check.Passed = investigation.Candidate
		check.Expected = "the situation is a candidate"
		check.Observed = "raised or closed"
		if investigation.Candidate {
			check.Observed = "a candidate"
		}
	case CheckTurnCount:
		check.Passed = c.withinBounds(records.Turns)
		check.Expected = c.boundsText() + " turns"
		check.Observed = records.Turns
	case CheckTokenCount:
		check.Passed = c.withinBounds(records.Tokens)
		check.Expected = c.boundsText() + " tokens"
		check.Observed = records.Tokens
	}
	check.Summary = fmt.Sprintf("Expected %v.", check.Expected)
	if !check.Passed {
		check.Summary = fmt.Sprintf("Expected %v; observed %v.", check.Expected, check.Observed)
	}
	return check
}

func (c CheckSpec) withinBounds(count int) bool {
	return (c.Min == nil || count >= *c.Min) && (c.Max == nil || count <= *c.Max)
}

func (c CheckSpec) boundsText() string {
	switch {
	case c.Min != nil && c.Max != nil:
		return fmt.Sprintf("between %d and %d", *c.Min, *c.Max)
	case c.Min != nil:
		return fmt.Sprintf("at least %d", *c.Min)
	default:
		return fmt.Sprintf("at most %d", *c.Max)
	}
}

func (c CheckSpec) matchesEntity(entity RecordedEntity) bool {
	return entity.Kind == c.EntityKind && entity.Name == c.Name
}

// matchesChangePoint reports whether the evidence is of the check's event kind, with each of its attributes.
func (c CheckSpec) matchesChangePoint(evidence CitedEvidence) bool {
	if evidence.EventKind != c.EventKind {
		return false
	}
	for key, value := range c.Attribute {
		if !reflect.DeepEqual(evidence.Attributes[key], value) {
			return false
		}
	}
	return true
}

func (c CheckSpec) entityText() string {
	return fmt.Sprintf("an output citing the %s %q", c.EntityKind, c.Name)
}

func (c CheckSpec) matchesRead(read RecordedRead) bool {
	return (c.Subject == "" || read.Subject == c.Subject) &&
		(c.Tool == "" || read.Tool == c.Tool) &&
		(c.Outcome == "" || read.Outcome == c.Outcome)
}

func citedEntityNames(outputs []RecordedOutput) []string {
	names := make([]string, 0)
	for _, output := range outputs {
		for _, evidence := range output.Evidence {
			for _, entity := range evidence.Entities {
				name := entity.Kind + " " + entity.Name
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
	}
	return names
}

// PhaseCheckIDs returns the ID each check of each phase is recorded under: its kind and parameters, with the
// phase appended when an earlier phase already recorded that ID.
func (s *Scenario) PhaseCheckIDs() [][]string {
	seen := mapset.NewSet[string]()
	ids := make([][]string, len(s.Phases))
	for phaseIndex, phase := range s.Phases {
		for _, check := range phase.Check {
			id := check.id()
			if !seen.Add(id) {
				id = fmt.Sprintf("%s@phase%d", id, phaseIndex+1)
			}
			ids[phaseIndex] = append(ids[phaseIndex], id)
		}
	}
	return ids
}

// InvestigationOutputs is what an investigation published, for people to read in a result.
type InvestigationOutputs struct {
	Report     string   `json:"report"`
	NextChecks []string `json:"next_checks"`
	Findings   []string `json:"findings"`
	Hypotheses []string `json:"hypotheses"`
	Answers    []string `json:"answers"`
}

// Outputs returns the latest report and the latest version of each other output.
func (r InvestigationRecords) Outputs() InvestigationOutputs {
	outputs := InvestigationOutputs{NextChecks: []string{}, Findings: []string{}, Hypotheses: []string{}, Answers: []string{}}
	if latest := r.latestReport(); latest != nil {
		outputs.Report = latest.Text
		outputs.NextChecks = append(outputs.NextChecks, latest.NextChecks...)
	}
	titled := func(output RecordedOutput) string {
		return output.Title + "\n" + output.Text
	}
	for _, finding := range r.Findings {
		outputs.Findings = append(outputs.Findings, titled(finding))
	}
	for _, hypothesis := range r.Hypotheses {
		outputs.Hypotheses = append(outputs.Hypotheses, titled(hypothesis))
	}
	for _, answer := range r.Answers {
		outputs.Answers = append(outputs.Answers, titled(answer))
	}
	return outputs
}
