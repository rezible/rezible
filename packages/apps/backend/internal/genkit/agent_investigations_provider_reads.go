package genkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	"github.com/rezible/rezible/ent/predicate"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/environments"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
	"github.com/rezible/rezible/pkg/projections"
)

// introduceSources says which sources the agent can read, and why not, without calling a provider.
func (i *investigationInvocation) introduceSources(ctx context.Context) *rezai.InvestigationSources {
	sources := integrations.LoadSources(ctx, i.integrations)
	return &rezai.InvestigationSources{Logs: sources.Logs, Metrics: sources.Metrics, Changes: sources.Changes}
}

// listServices lists the containers holding a service.name linking attribute, optionally only those whose
// normalized name contains the given name.
func (i *investigationInvocation) listServices(ctx context.Context, input rezai.ListServicesArgs) (*rezai.TextToolResult, error) {
	page, pageErr := normalizeAnalysisPage(input.Page, input.PageSize)
	if pageErr != nil {
		return nil, pageErr
	}
	name := projections.NormalizeString(input.Name)
	if name == "" && strings.TrimSpace(input.Name) != "" {
		return nil, fmt.Errorf("%w: name %q has no name once normalized", errs.ErrInvalidInput, input.Name)
	}
	params := rez.ListKnowledgeEntitiesParams{
		ListParams:           page,
		Categories:           []kne.Category{kne.CategoryContainer},
		LinkingAttribute:     projections.LinkingAttributeServiceName,
		LinkingValueContains: name,
	}
	services, listErr := i.knowledge.ListEntities(ctx, params)
	if listErr != nil {
		return nil, fmt.Errorf("list services: %w", listErr)
	}
	if services.Total == 0 {
		text := "No services are known."
		if name != "" {
			text = fmt.Sprintf("No service's name contains %q.", name)
		}
		return &rezai.TextToolResult{Text: text}, nil
	}
	serviceIDs := make([]uuid.UUID, len(services.Data))
	for index, service := range services.Data {
		serviceIDs[index] = service.ID
	}
	ancestors, ancestorsErr := i.knowledge.ListAncestors(ctx, serviceIDs)
	if ancestorsErr != nil {
		return nil, fmt.Errorf("list service ancestors: %w", ancestorsErr)
	}
	lines := make([]string, len(services.Data))
	for index, service := range services.Data {
		lines[index] = i.renderEntityLine(service)
		for _, ancestor := range ancestors[service.ID] {
			if ancestor.Category == kne.CategorySystem {
				lines[index] += " system=" + i.renderEntityName(ancestor)
				break
			}
		}
	}
	return i.textPageResult(strings.Join(lines, "\n"), page, services.Total, len(services.Data)), nil
}

func (i *investigationInvocation) listChanges(ctx context.Context, input rezai.ListChangesArgs) (*rezai.TextToolResult, error) {
	service, resolveErr := i.resolveService(ctx, input.Service)
	if resolveErr != nil {
		return nil, resolveErr
	}
	start, end, rangeErr := i.parseRange(input.Start, input.End)
	if rangeErr != nil {
		return nil, rangeErr
	}
	envScope, scopeErr := i.parseEnvironmentScope(input.Environment, input.Segments)
	if scopeErr != nil {
		return nil, scopeErr
	}
	params := rez.ListServiceChangesParams{
		ServiceEntityID:  service.ID,
		Start:            start,
		End:              end,
		EnvironmentScope: envScope,
	}
	changes, changesErr := i.changePoints.ListServiceChanges(ctx, params)
	if changesErr != nil {
		return nil, fmt.Errorf("list service changes: %w", changesErr)
	}

	var lines []string
	for _, deployment := range slices.Concat(changes.Deployments, changes.OtherEnvironments) {
		lines = append(lines, i.renderDeploymentLine(deployment))
		for _, change := range deployment.MergedChanges {
			lines = append(lines, "  "+i.renderMergedChangeLine(change))
		}
		if deployment.MergedChangesCut {
			lines = append(lines, "  merged changes cut: more were linked than are listed")
		}
	}
	if len(lines) == 0 {
		lines = append(lines, "No deployments in the window.")
	}
	for _, limit := range changes.Limits {
		lines = append(lines, "limit: "+limit)
	}
	// The note is the suffix, so a cut listing keeps it.
	var note string
	switch deployments := integrations.LoadSources(ctx, i.integrations).Changes; deployments.State {
	case rezai.SourceUnavailable:
		note = fmt.Sprintf("\nnote: deployments are not reported (%s), so any listed were reported earlier", deployments.Reason)
	case rezai.SourceUnknown:
		note = fmt.Sprintf("\nnote: whether deployments are reported could not be checked (%s), so deployments may be missing", deployments.Reason)
	}
	return &rezai.TextToolResult{Text: limitedAnalysisResultText(strings.Join(lines, "\n"), note)}, nil
}

// parseEnvironmentScope reads list_changes' environment scope: an environment ref and segment refs, with ""
// for one not stated. No environment is no scope.
func (i *investigationInvocation) parseEnvironmentScope(environmentRef string, segmentRefs []string) (*rez.EnvironmentScope, error) {
	if environmentRef == "" {
		if len(segmentRefs) > 0 {
			return nil, fmt.Errorf("%w: segments need an environment", errs.ErrInvalidInput)
		}
		return nil, nil
	}
	environmentID, resolveErr := i.resolveRef(environmentRef)
	if resolveErr != nil {
		return nil, fmt.Errorf("environment: %w", resolveErr)
	}
	envScope := &rez.EnvironmentScope{EnvironmentID: environmentID}
	for _, ref := range segmentRefs {
		if strings.TrimSpace(ref) == "" {
			envScope.SegmentIDs = append(envScope.SegmentIDs, uuid.Nil)
			continue
		}
		segmentID, segmentErr := i.resolveRef(ref)
		if segmentErr != nil {
			return nil, fmt.Errorf("segment: %w", segmentErr)
		}
		envScope.SegmentIDs = append(envScope.SegmentIDs, segmentID)
	}
	return envScope, nil
}

// formatSegmentRefs formats an environment scope's segments as list_changes reads them, "" for one not stated.
func (i *investigationInvocation) formatSegmentRefs(segmentIDs []uuid.UUID) []string {
	refs := make([]string, len(segmentIDs))
	for index, id := range segmentIDs {
		if id != uuid.Nil {
			refs[index] = i.formatRef(id)
		}
	}
	return refs
}

func (i *investigationInvocation) renderDeploymentLine(deployment rez.ServiceDeployment) string {
	point := deployment.Deployment.ChangePoint
	environmentName := ""
	if point.Edges.Environment != nil {
		environmentName = point.Edges.Environment.DisplayName
	}
	var segmentPath []string
	if deployment.Segment != nil {
		segmentPath = deployment.Segment.Path
	}
	fields := []string{
		"deployment " + i.formatRef(deployment.Deployment.Involvement.EvidenceID),
		"deployed_at=" + deployment.DeployedAt.UTC().Format(time.RFC3339Nano),
		fmt.Sprintf("environment_scope=%q", limitedAnalysisDescription(environments.EnvironmentScopeLabel(environmentName, segmentPath, deployment.Relation))),
	}
	if deployment.Segment != nil {
		fields = append(fields, "segment="+i.formatRef(deployment.Segment.ID))
	}
	if deployment.Relation != "" {
		fields = append(fields, "relation="+string(deployment.Relation))
	}
	fields = append(fields,
		"status="+deployment.Status,
		"commit="+deployment.Sha,
		"version="+deployment.Version,
		"url="+deployment.URL,
	)
	switch {
	case deployment.RepositoryEntityID == nil:
		fields = append(fields, "repository=none (no merged changes can be linked)")
	case !deployment.RepositorySeenByCodeForge:
		fields = append(fields, fmt.Sprintf("repository=%q (not seen by a code forge, so no merged changes can be linked)", deployment.RepositoryName))
	default:
		fields = append(fields, fmt.Sprintf("repository=%q", deployment.RepositoryName))
	}
	if deployment.PreviousDeployedAt != nil {
		fields = append(fields, "previous_deployed_at="+deployment.PreviousDeployedAt.UTC().Format(time.RFC3339Nano))
	}
	if deployment.LinkageCoverage != nil {
		fields = append(fields, "merged_change_coverage="+string(*deployment.LinkageCoverage))
	}
	return strings.Join(fields, " ")
}

func (i *investigationInvocation) renderMergedChangeLine(change rez.LinkedMergedChange) string {
	proposal := change.Proposal
	mergedAt := ""
	if proposal.MergedAt != nil {
		mergedAt = proposal.MergedAt.UTC().Format(time.RFC3339Nano)
	}
	fields := []string{
		"merged_change " + i.formatRef(change.RepositoryEvidenceID),
		"number=" + strconv.Itoa(proposal.Number),
		fmt.Sprintf("title=%q", limitedAnalysisDescription(proposal.Title)),
		"author=" + proposal.Author,
		"merged_at=" + mergedAt,
		"link=" + string(change.Link),
	}
	return strings.Join(fields, " ")
}

// logRead is a validated log read: the service, the range and the service's identity for the log source.
type logRead struct {
	service    *ent.KnowledgeEntity
	source     *integrations.LogSource
	identity   integrations.LogService
	start, end time.Time
}

func (i *investigationInvocation) searchLogs(ctx context.Context, input rezai.SearchLogsArgs) (*rezai.SearchLogsToolResult, error) {
	target, prepareErr := i.prepareLogRead(ctx, input.Service, input.Start, input.End)
	if prepareErr != nil {
		return nil, prepareErr
	}
	params := integrations.LogSearchParams{
		Service:  target.identity,
		Start:    target.start,
		End:      target.end,
		Contains: input.Contains,
		Limit:    input.Limit,
	}
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}

	run, startErr := i.startProviderRead(ctx, rezai.SearchLogsTool.Name(), target.service.ID, target.source.Installation.ID, input)
	if startErr != nil {
		return nil, startErr
	}
	searched, searchErr := target.source.Querier.SearchLogs(ctx, params)
	if searchErr != nil {
		return nil, i.failProviderRead(ctx, run, nil, searchErr)
	}
	record := i.providerReadRecord(searched.Read)
	labels, items := i.collapseLogLines(searched.Lines)
	result := &rezai.SearchLogsToolResult{
		ProviderReadRef: i.formatRef(run.id),
		ServiceRef:      i.formatRef(target.service.ID),
		ServiceName:     searched.Service.Value,
		Labels:          labels,
		Items:           items,
		Limits:          searched.Read.Limits,
		BudgetRemaining: run.budgetRemaining,
	}
	if len(result.Items) == 0 {
		result.Note = noLogsNote("lines", searched.Service)
	}
	if finishErr := i.finishProviderRead(ctx, run, record); finishErr != nil {
		return nil, finishErr
	}
	i.keepReadItems(run.id, labels, items)
	return result, nil
}

func (i *investigationInvocation) countLogs(ctx context.Context, input rezai.CountLogsArgs) (*rezai.CountLogsToolResult, error) {
	target, prepareErr := i.prepareLogRead(ctx, input.Service, input.Start, input.End)
	if prepareErr != nil {
		return nil, prepareErr
	}
	params := integrations.LogCountParams{
		Service:  target.identity,
		Start:    target.start,
		End:      target.end,
		Contains: input.Contains,
		Step:     time.Duration(max(0, math.Ceil(target.end.Sub(target.start).Seconds()/rezai.MaxCountLogsPoints))) * time.Second,
	}
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}

	run, startErr := i.startProviderRead(ctx, rezai.CountLogsTool.Name(), target.service.ID, target.source.Installation.ID, input)
	if startErr != nil {
		return nil, startErr
	}
	counted, countErr := target.source.Querier.CountLogs(ctx, params)
	if countErr != nil {
		return nil, i.failProviderRead(ctx, run, nil, countErr)
	}
	result := &rezai.CountLogsToolResult{
		ProviderReadRef: i.formatRef(run.id),
		ServiceRef:      i.formatRef(target.service.ID),
		ServiceName:     counted.Service.Value,
		Items:           make([]rezai.ProviderReadItem, len(counted.Points)),
		Limits:          counted.Read.Limits,
		BudgetRemaining: run.budgetRemaining,
	}
	hasLines := false
	for index, point := range counted.Points {
		value := point.Value
		result.Items[index] = rezai.ProviderReadItem{Ref: itemRef(index), Time: point.Time, Value: &value}
		hasLines = hasLines || point.Value > 0
	}
	if !hasLines {
		result.Note = noLogsNote("lines counted", counted.Service)
	}
	record := i.providerReadRecord(counted.Read)
	if finishErr := i.finishProviderRead(ctx, run, record); finishErr != nil {
		return nil, finishErr
	}
	i.keepReadItems(run.id, nil, result.Items)
	return result, nil
}

// signalMetricRead is a validated read of an alert's own metric: the alert, its episode's expression, the one
// source reporting it as a rule, and the range with how its defaults were cut.
type signalMetricRead struct {
	alertID    uuid.UUID
	metric     *rez.ObservationMetric
	source     *integrations.MetricSource
	start, end time.Time
	limits     []string
}

func (i *investigationInvocation) readSignalMetric(ctx context.Context, input rezai.ReadSignalMetricArgs) (*rezai.ReadSignalMetricToolResult, error) {
	target, prepareErr := i.prepareSignalMetricRead(ctx, input)
	if prepareErr != nil {
		return nil, prepareErr
	}
	params := integrations.MetricRangeParams{
		Query:     target.metric.Expression,
		Start:     target.start,
		End:       target.end,
		Step:      time.Duration(math.Ceil(target.end.Sub(target.start).Seconds()/rezai.SignalMetricPoints)) * time.Second,
		KeepFirst: target.metric.ActiveLabels,
	}
	if validateErr := params.Validate(); validateErr != nil {
		return nil, validateErr
	}

	run, startErr := i.startProviderRead(ctx, rezai.ReadSignalMetricTool.Name(), target.alertID, target.source.Installation.ID, input)
	if startErr != nil {
		return nil, startErr
	}
	queried, queryErr := target.source.Querier.QueryMetricRange(ctx, params)
	if queryErr != nil {
		failed := rezai.ProviderReadRecord{
			Query:  params.Query,
			Start:  params.Start,
			End:    params.End,
			Step:   params.Step.String(),
			Limits: slices.Concat([]string{}, target.limits),
		}
		if queried != nil {
			failed = i.providerReadRecord(queried.Read)
			failed.Limits = slices.Concat(target.limits, failed.Limits)
		}
		return nil, i.refuseSignalMetric(target.alertID, i.failProviderRead(ctx, run, &failed, queryErr))
	}
	record := i.providerReadRecord(queried.Read)
	record.Limits = slices.Concat(target.limits, record.Limits)
	result := &rezai.ReadSignalMetricToolResult{
		ProviderReadRef:  i.formatRef(run.id),
		SignalRef:        i.formatRef(target.alertID),
		Expression:       queried.Read.Query,
		DataSource:       queried.Read.DataSourceUID,
		ExpressionOrigin: target.metric.ExpressionOrigin,
		Start:            queried.Read.Start,
		End:              queried.Read.End,
		Step:             record.Step,
		Series:           make([]rezai.SignalMetricSeries, len(queried.Series)),
		Limits:           record.Limits,
		Reading:          rezai.SignalMetricReading,
		BudgetRemaining:  run.budgetRemaining,
	}
	for index, series := range queried.Series {
		record.Series = append(record.Series, series.Labels)
		items := make([]rezai.ProviderReadItem, len(series.Points))
		for point, value := range series.Points {
			items[point] = rezai.ProviderReadItem{Ref: fmt.Sprintf("%d.%d", index+1, point+1), Time: value.Time, Value: &value.Value}
			if math.IsNaN(value.Value) || math.IsInf(value.Value, 0) {
				// JSON cannot carry NaN or an infinity, so the value is given as Prometheus writes it.
				items[point].Value = nil
				items[point].Text = strconv.FormatFloat(value.Value, 'f', -1, 64)
			}
		}
		result.Series[index] = rezai.SignalMetricSeries{Labels: series.Labels, Items: items}
	}
	if len(result.Series) == 0 {
		result.Note = "No values for this expression in this range."
	}
	if finishErr := i.finishProviderRead(ctx, run, record); finishErr != nil {
		return nil, finishErr
	}
	i.keepReadItems(run.id, nil, signalMetricItems(result.Series))
	return result, nil
}

// signalMetricItems are the points of a read_signal_metric result as citable items, each with its series' labels.
func signalMetricItems(series []rezai.SignalMetricSeries) []rezai.ProviderReadItem {
	var items []rezai.ProviderReadItem
	for _, s := range series {
		for _, item := range s.Items {
			item.Labels = s.Labels
			items = append(items, item)
		}
	}
	return items
}

// prepareSignalMetricRead validates a read of an alert's metric before it is recorded: the alert, its episode's
// expression, the range and the one source reporting the expression as the alert's rule. A refusal here does not
// count against the budget. One about the alert, or a default range with no time left after the cut, is kept for
// the rest of the turn.
func (i *investigationInvocation) prepareSignalMetricRead(ctx context.Context, input rezai.ReadSignalMetricArgs) (*signalMetricRead, error) {
	alertID, resolveErr := i.resolveRef(input.Signal)
	observation, observed := i.metricSources[alertID]
	if resolveErr != nil || !observed {
		return nil, rezai.Refusal("That ref is not an alert of this situation.")
	}
	if refusal := i.signalMetricRefusal(alertID); refusal != nil {
		return nil, refusal
	}

	metric, metricErr := i.situations.ReadObservationMetric(ctx, observation)
	if metricErr != nil {
		return nil, fmt.Errorf("read alert observation metric: %w", metricErr)
	}
	if metric.Expression == "" {
		refusal := rezai.Refusal("This alert's notifications include no query Rezible can run.")
		return nil, i.refuseSignalMetric(alertID, refusal)
	}
	start, end, limits, rangeErr := i.signalMetricRange(metric, input.Start, input.End)
	if errors.Is(rangeErr, errSignalMetricEmptyRange) && input.Start == "" && input.End == "" {
		return nil, i.refuseSignalMetric(alertID, rangeErr)
	}
	if rangeErr != nil {
		return nil, rangeErr
	}
	source, sourceErr := i.lookupAlertingRuleSource(ctx, metric)
	if sourceErr != nil {
		if errors.Is(sourceErr, rezai.ErrToolRefused) {
			return nil, i.refuseSignalMetric(alertID, sourceErr)
		}
		return nil, sourceErr
	}
	return &signalMetricRead{alertID: alertID, metric: metric, source: source, start: start, end: end, limits: limits}, nil
}

// lookupAlertingRuleSource returns the one configured metrics source reporting the alert's rule with its exact
// expression, asking each for its rules with the alert's name. A refusal says why there is no such source.
func (i *investigationInvocation) lookupAlertingRuleSource(ctx context.Context, metric *rez.ObservationMetric) (*integrations.MetricSource, error) {
	resolved, resolveErr := i.integrations.ResolveInstalled(ctx)
	if resolveErr != nil {
		slog.ErrorContext(ctx, "resolve installed integrations for a metric read", "error", resolveErr)
		return nil, rezai.Refusal("Metrics cannot be read: installed integrations could not be loaded.")
	}
	sources, availability := integrations.MetricSources(resolved)
	if !availability.Available {
		return nil, rezai.Refusal(fmt.Sprintf("Metrics cannot be read: %s.", availability.Reason))
	}
	candidates := make([]integrations.AlertingRuleCandidate, len(sources))
	for index, source := range sources {
		rules, rulesErr := source.Querier.ListAlertingRules(ctx, metric.SourceName)
		if rulesErr != nil {
			slog.ErrorContext(ctx, "list alerting rules of a metrics source", "integration_id", source.Installation.ID, "error", rulesErr)
		}
		candidates[index] = integrations.AlertingRuleCandidate{Source: source, Rules: rules, LookupFailed: rulesErr != nil}
	}
	source, selectErr := integrations.SelectAlertingRuleSource(candidates, metric.SourceName, metric.Expression)
	switch {
	case errors.Is(selectErr, integrations.ErrNoAlertingRule):
		return nil, rezai.Refusal("No connected metrics source reports a rule with this alert's expression, so it is not run.")
	case errors.Is(selectErr, integrations.ErrSeveralAlertingRuleSources):
		return nil, rezai.Refusal("Several connected metrics sources report this rule, so Rezible cannot tell which the alert came from.")
	case errors.Is(selectErr, integrations.ErrSelectionIncomplete):
		return nil, rezai.Refusal("A connected metrics source's rules could not be read, so Rezible cannot tell which source the alert came from.")
	case selectErr != nil:
		return nil, fmt.Errorf("select alerting rule source: %w", selectErr)
	}
	return source, nil
}

// errSignalMetricEmptyRange refuses a read of an alert's metric whose range has no time left after the cut.
var errSignalMetricEmptyRange = rezai.Refusal("The range has no time within this situation's read window.")

// signalMetricRange returns the range of an alert's metric read and the limits that cut it. A supplied endpoint
// follows the provider read window and range rules; an omitted start is SignalMetricLeadIn before the episode
// first fired and an omitted end is when it closed, or now, both cut to the window. A range longer than the
// limit keeps the part next to a supplied endpoint, or the last part when neither was supplied.
func (i *investigationInvocation) signalMetricRange(metric *rez.ObservationMetric, rawStart, rawEnd string) (time.Time, time.Time, []string, error) {
	start, startErr := i.parseOptionalTime("start", rawStart)
	if startErr != nil {
		return time.Time{}, time.Time{}, nil, startErr
	}
	end, endErr := i.parseOptionalTime("end", rawEnd)
	if endErr != nil {
		return time.Time{}, time.Time{}, nil, endErr
	}
	window := i.providerReadWindow
	if window == nil {
		return time.Time{}, time.Time{}, nil, i.checkProviderReadWindow(start, end)
	}
	windowEnd := i.clock.Now()
	if window.End != nil {
		windowEnd = *window.End
	}

	var limits []string
	if rawStart == "" {
		start = metric.StartedAt.Add(-rezai.SignalMetricLeadIn)
		if start.Before(window.Start) {
			start = window.Start
			limits = append(limits, "the default start was moved to the start of the provider read window")
		}
	}
	if rawEnd == "" {
		end = i.clock.Now()
		if metric.FinishedAt != nil {
			end = *metric.FinishedAt
		}
		if end.After(windowEnd) {
			end = windowEnd
			limits = append(limits, "the default end was moved to the end of the provider read window")
		}
	}
	if windowErr := i.checkProviderReadWindow(start, end); windowErr != nil {
		return time.Time{}, time.Time{}, nil, windowErr
	}
	if rawStart != "" && rawEnd != "" {
		if !end.After(start) {
			return time.Time{}, time.Time{}, nil, fmt.Errorf("%w: end must be after start", errs.ErrInvalidInput)
		}
		if end.Sub(start) > integrations.MaxTelemetryReadRange {
			return time.Time{}, time.Time{}, nil, fmt.Errorf("%w: range of %s is longer than the %s limit", errs.ErrInvalidInput, end.Sub(start), integrations.MaxTelemetryReadRange)
		}
		return start, end, nil, nil
	}

	maxRange := integrations.MaxTelemetryReadRange
	hours := int(maxRange.Hours())
	if end.Sub(start) > maxRange {
		switch {
		case rawStart != "":
			end = start.Add(maxRange)
			limits = append(limits, fmt.Sprintf("kept the %d hours after start", hours))
		case rawEnd != "":
			start = end.Add(-maxRange)
			limits = append(limits, fmt.Sprintf("kept the %d hours before end", hours))
		default:
			start = end.Add(-maxRange)
			limits = append(limits, fmt.Sprintf("kept the last %d hours", hours))
		}
	}
	if !end.After(start) {
		if rawStart != "" || rawEnd != "" {
			return time.Time{}, time.Time{}, nil, rezai.Refusal("end must be after start; pass both start and end when querying outside the episode's default range.")
		}
		return time.Time{}, time.Time{}, nil, errSignalMetricEmptyRange
	}
	return start, end, limits, nil
}

// signalMetricRefusal returns the turn's earlier refusal of a read of the alert's metric, or nil.
func (i *investigationInvocation) signalMetricRefusal(alertID uuid.UUID) error {
	i.signalMetricMu.Lock()
	defer i.signalMetricMu.Unlock()
	return i.signalMetricRefusals[alertID]
}

// refuseSignalMetric keeps the refusal of a read of the alert's metric for the rest of the turn, and returns it.
func (i *investigationInvocation) refuseSignalMetric(alertID uuid.UUID, refusal error) error {
	i.signalMetricMu.Lock()
	defer i.signalMetricMu.Unlock()
	i.signalMetricRefusals[alertID] = refusal
	return refusal
}

// collapseLogLines returns the labels every line carries with the same value, and the lines, newest first, each
// keeping only its other labels. Lines with the same other labels and the same text once identifiers are masked
// are grouped into one item, at the place of its newest line, with that line's text and the group's count.
func (i *investigationInvocation) collapseLogLines(lines []integrations.LogLine) (map[string]string, []rezai.ProviderReadItem) {
	collapsed := make([]rezai.ProviderReadItem, 0, len(lines))
	if len(lines) == 0 {
		return nil, collapsed
	}
	shared := maps.Clone(lines[0].Labels)
	for _, line := range lines[1:] {
		maps.DeleteFunc(shared, func(key, value string) bool {
			lineValue, present := line.Labels[key]
			return !present || lineValue != value
		})
	}
	type groupKey struct{ labels, text string }
	groups := make(map[groupKey]int, len(lines))
	for _, line := range lines {
		own := maps.Clone(line.Labels)
		maps.DeleteFunc(own, func(key, _ string) bool {
			_, isShared := shared[key]
			return isShared
		})
		if len(own) == 0 {
			own = nil
		}
		encodedLabels, _ := json.Marshal(own)
		key := groupKey{labels: string(encodedLabels), text: logLineIdentifiers.ReplaceAllString(line.Line, "#")}
		if index, seen := groups[key]; seen {
			group := &collapsed[index]
			earliest := line.Time
			group.Count = max(group.Count, 1) + 1
			group.Earliest = &earliest
			continue
		}
		groups[key] = len(collapsed)
		collapsed = append(collapsed, rezai.ProviderReadItem{Ref: itemRef(len(collapsed)), Time: line.Time, Text: line.Line, Labels: own})
	}
	if len(shared) == 0 {
		shared = nil
	}
	return shared, collapsed
}

// logLineIdentifiers matches the identifiers masked when grouping log lines: UUIDs, runs of 8 or more hex digits
// and runs of 6 or more decimal digits. Durations and status codes are shorter and stay distinct.
var logLineIdentifiers = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}|[0-9a-fA-F]{8,}|[0-9]{6,}`)

// itemRef is the ref of the item at the index of a read's items: 1 to N in the order returned.
func itemRef(index int) string {
	return strconv.Itoa(index + 1)
}

// noLogsNote says that the service had no lines, and why that may be when it was read by its display name.
func noLogsNote(what string, service integrations.LogServiceName) string {
	if service.FromAlias {
		return fmt.Sprintf("No %s for %q in this range.", what, service.Value)
	}
	return fmt.Sprintf("No %s for %q in this range. The logs integration has not reported this service's name, so its display name was used; its logs may carry another name.",
		what, service.Value)
}

// prepareLogRead validates a log read before it is recorded: the service, the window and the log source. A
// refusal here does not count against the budget.
func (i *investigationInvocation) prepareLogRead(ctx context.Context, serviceValue, rawStart, rawEnd string) (*logRead, error) {
	service, resolveErr := i.resolveService(ctx, serviceValue)
	if resolveErr != nil {
		return nil, resolveErr
	}
	start, end, rangeErr := i.parseRange(rawStart, rawEnd)
	if rangeErr != nil {
		return nil, rangeErr
	}
	if windowErr := i.checkProviderReadWindow(start, end); windowErr != nil {
		return nil, windowErr
	}
	selection, selectErr := i.selectLogSource(ctx, service)
	if selectErr != nil {
		return nil, selectErr
	}
	return &logRead{service: service, source: selection.Source, identity: selection.Service, start: start, end: end}, nil
}

// selectLogSource chooses the configured log source that reads the service, by the service's aliases from each.
// A refusal says why none can be chosen.
func (i *investigationInvocation) selectLogSource(ctx context.Context, service *ent.KnowledgeEntity) (*integrations.LogSelection, error) {
	resolved, resolveErr := i.integrations.ResolveInstalled(ctx)
	if resolveErr != nil {
		slog.ErrorContext(ctx, "resolve installed integrations for a log read", "error", resolveErr)
		return nil, rezai.Refusal("Logs cannot be read: installed integrations could not be loaded.")
	}
	sources, availability := integrations.LogSources(resolved)
	if !availability.Available {
		return nil, rezai.Refusal(fmt.Sprintf("Logs cannot be read: %s.", availability.Reason))
	}
	candidates := make([]integrations.LogCandidate, len(sources))
	for index, source := range sources {
		aliases, complete := i.logSourceAliases(ctx, service.ID, source.Installation)
		candidates[index] = integrations.LogCandidate{Source: source, Aliases: aliases, Incomplete: !complete}
	}
	selection, selectErr := integrations.SelectLogSource(candidates, service.State.DisplayName)
	switch {
	case errors.Is(selectErr, integrations.ErrSeveralLogSources):
		return nil, rezai.Refusal("Several connected log sources could hold this service's logs, so Rezible cannot tell which to read.")
	case errors.Is(selectErr, integrations.ErrSelectionIncomplete):
		return nil, rezai.Refusal("The service's names in a connected log source could not be loaded, so Rezible cannot tell which source to read.")
	case selectErr != nil:
		return nil, fmt.Errorf("select log source: %w", selectErr)
	}
	return selection, nil
}

// resolveService returns the service a tool names by ref or by name. A value that parses as a UUID is a ref;
// anything else is a name, matched like listServices and required to match exactly one service.
func (i *investigationInvocation) resolveService(ctx context.Context, value string) (*ent.KnowledgeEntity, error) {
	if _, parseErr := uuid.Parse(value); parseErr == nil {
		serviceID, resolveErr := i.resolveRef(value)
		if resolveErr != nil {
			return nil, fmt.Errorf("service: %w", resolveErr)
		}
		service, serviceErr := i.knowledge.GetEntity(ctx, serviceID, rez.KnowledgeEntityExpand{})
		if serviceErr != nil {
			return nil, fmt.Errorf("read service: %w", serviceErr)
		}
		if service.Category != kne.CategoryContainer {
			return nil, fmt.Errorf("%w: service %s is a %s/%s, not a service", errs.ErrInvalidInput, value, service.Category, service.Kind)
		}
		return service, nil
	}

	name := projections.NormalizeString(value)
	if name == "" {
		return nil, fmt.Errorf("%w: service %q is not a ref and has no name once normalized", errs.ErrInvalidInput, value)
	}
	params := rez.ListKnowledgeEntitiesParams{
		ListParams:           ent.ListParams{PageSize: analysisToolMaxPageSize},
		Categories:           []kne.Category{kne.CategoryContainer},
		LinkingAttribute:     projections.LinkingAttributeServiceName,
		LinkingValueContains: name,
	}
	services, listErr := i.knowledge.ListEntities(ctx, params)
	if listErr != nil {
		return nil, fmt.Errorf("list services: %w", listErr)
	}
	switch len(services.Data) {
	case 0:
		return nil, fmt.Errorf("%w: No service's name contains %q.", errs.ErrInvalidInput, name)
	case 1:
		return services.Data[0], nil
	}
	lines := make([]string, len(services.Data))
	for index, service := range services.Data {
		lines[index] = i.renderEntityLine(service)
	}
	return nil, fmt.Errorf("%w: Several services' names contain %q; call again with one of their refs:\n%s", errs.ErrInvalidInput, name, strings.Join(lines, "\n"))
}

// Paging of a service's aliases from a log source: past logAliasMaxPages, the aliases are incomplete.
const (
	logAliasPageSize = 100
	logAliasMaxPages = 10
)

// logSourceAliases returns the resource refs of the service's aliases from a log installation: the service
// names it states, for the integration to choose the value its logs are read by. Aliases the source has stopped
// confirming past their expiry, or withdrawn, are left out. complete is false when they could not all be loaded.
func (i *investigationInvocation) logSourceAliases(ctx context.Context, serviceID uuid.UUID, installation *ent.Integration) (refs []string, complete bool) {
	predicates := []predicate.KnowledgeSubjectAlias{
		ksa.EntityID(serviceID),
		ksa.Provider(installation.Provider),
		ksa.ProviderNamespace(installation.ID.String()),
		ksa.WithdrawnAtIsNil(),
		ksa.Or(ksa.ExpiresAtIsNil(), ksa.ExpiresAtGTE(i.clock.Now())),
	}
	total := -1
	for page := 1; page <= logAliasMaxPages; page++ {
		params := rez.ListKnowledgeSubjectAliasesParams{
			ListParams: ent.ListParams{Page: page, PageSize: logAliasPageSize, OrderAsc: true},
			Predicates: predicates,
		}
		aliases, listErr := i.knowledge.ListSubjectAliases(ctx, params)
		if listErr != nil {
			slog.ErrorContext(ctx, "list service aliases from a log source", "integration_id", installation.ID, "error", listErr)
			return refs, false
		}
		// Pages are read by offset, so aliases that change between pages can be skipped: a changed total or a
		// short page leaves the aliases incomplete.
		if total >= 0 && aliases.Total != total {
			return refs, false
		}
		total = aliases.Total
		for _, alias := range aliases.Data {
			refs = append(refs, alias.ProviderResourceRef)
		}
		if len(refs) >= total {
			return refs, true
		}
		if len(aliases.Data) < logAliasPageSize {
			return refs, false
		}
	}
	return refs, false
}

// checkProviderReadWindow refuses a range outside the window: from ProviderReadLeadIn before the situation
// opened until it closed, or until now while it is open.
func (i *investigationInvocation) checkProviderReadWindow(start, end time.Time) error {
	window := i.providerReadWindow
	if window == nil {
		return rezai.Refusal("This investigation has no situation, so it has no provider read window.")
	}
	windowEnd := i.clock.Now()
	if window.End != nil {
		windowEnd = *window.End
	}
	if start.Before(window.Start) {
		return rezai.Refusal(fmt.Sprintf("Start %s is before the provider read window, which starts at %s.",
			start.UTC().Format(time.RFC3339), window.Start.UTC().Format(time.RFC3339)))
	}
	if end.After(windowEnd) {
		return rezai.Refusal(fmt.Sprintf("End %s is after the provider read window, which ends at %s.",
			end.UTC().Format(time.RFC3339), windowEnd.UTC().Format(time.RFC3339)))
	}
	return nil
}

// providerReadRun is a provider read recorded as running.
type providerReadRun struct {
	id              uuid.UUID
	budgetRemaining int
}

// startProviderRead records a read of the entity, a service or an alert, by the installation.
func (i *investigationInvocation) startProviderRead(ctx context.Context, toolName string, entityID, integrationID uuid.UUID, input any) (*providerReadRun, error) {
	encodedInput, encodeErr := json.Marshal(input)
	if encodeErr != nil {
		return nil, fmt.Errorf("encode provider read input: %w", encodeErr)
	}
	params := rez.StartProviderReadParams{
		AgentTurnID:        i.turnID,
		AgentTurnAttemptID: i.attemptID,
		ToolName:           toolName,
		SubjectEntityID:    &entityID,
		IntegrationID:      integrationID,
		Input:              encodedInput,
	}
	read, used, startErr := i.providerReads.StartProviderRead(ctx, params)
	if startErr != nil {
		return nil, fmt.Errorf("start provider read: %w", startErr)
	}
	return &providerReadRun{id: read.ID, budgetRemaining: rezai.MaxProviderReadsPerTurn - used}, nil
}

func (i *investigationInvocation) finishProviderRead(ctx context.Context, run *providerReadRun, record rezai.ProviderReadRecord) error {
	encodedRecord, recordErr := json.Marshal(record)
	if recordErr != nil {
		return fmt.Errorf("encode provider read record: %w", recordErr)
	}
	params := rez.FinishProviderReadParams{ID: run.id, Read: encodedRecord}
	if finishErr := i.providerReads.FinishProviderRead(ctx, params); finishErr != nil {
		return fmt.Errorf("record provider read: %w", finishErr)
	}
	return nil
}

// failProviderRead records a provider's failure, with the read's record when it is known before the read runs,
// and returns it to the agent as a refusal. A read cut short by the turn ending stays running and fails the turn.
func (i *investigationInvocation) failProviderRead(ctx context.Context, run *providerReadRun, record *rezai.ProviderReadRecord, readErr error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("provider read: %w", readErr)
	}
	params := rez.FinishProviderReadParams{ID: run.id, Error: readErr.Error()}
	if record != nil {
		encodedRecord, recordErr := json.Marshal(record)
		if recordErr != nil {
			return fmt.Errorf("encode provider read record: %w", recordErr)
		}
		params.Read = encodedRecord
	}
	if finishErr := i.providerReads.FinishProviderRead(ctx, params); finishErr != nil {
		return fmt.Errorf("record provider read failure: %w", finishErr)
	}
	return providerReadRefusal(readErr)
}

// providerReadRefusal says a provider read failed without its error, which can hold the provider's response or
// the query's URL. The error is kept with the recorded read.
func providerReadRefusal(readErr error) error {
	if errors.Is(readErr, integrations.ErrResponseTooLarge) {
		return rezai.Refusal(fmt.Sprintf("The provider read failed: %s. Read a shorter range.", integrations.ErrResponseTooLarge))
	}
	return rezai.Refusal("The provider read failed.")
}

func (i *investigationInvocation) providerReadRecord(read integrations.ReadRecord) rezai.ProviderReadRecord {
	record := rezai.ProviderReadRecord{
		DataSource: read.DataSourceUID,
		Query:      read.Query,
		Start:      read.Start,
		End:        read.End,
		Limits:     read.Limits,
		SourceURL:  read.ExploreURL,
	}
	if record.Limits == nil {
		record.Limits = []string{}
	}
	if read.Step > 0 {
		record.Step = read.Step.String()
	}
	return record
}

// parseRange parses a required RFC 3339 start and end.
func (i *investigationInvocation) parseRange(rawStart, rawEnd string) (time.Time, time.Time, error) {
	if rawStart == "" || rawEnd == "" {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: start and end are required", errs.ErrInvalidInput)
	}
	start, startErr := i.parseOptionalTime("start", rawStart)
	if startErr != nil {
		return time.Time{}, time.Time{}, startErr
	}
	end, endErr := i.parseOptionalTime("end", rawEnd)
	if endErr != nil {
		return time.Time{}, time.Time{}, endErr
	}
	return start, end, nil
}
