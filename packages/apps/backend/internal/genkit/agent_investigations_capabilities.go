package genkit

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	wcr "github.com/rezible/rezible/ent/watchcheckresult"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/firebase/genkit/go/ai"
	"github.com/google/uuid"

	"github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/knowledgegraph"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/pkg/situations"
	"github.com/rezible/rezible/pkg/watches"

	"github.com/rezible/rezible/ent"
	agtm "github.com/rezible/rezible/ent/agentmessage"
	at "github.com/rezible/rezible/ent/agentturn"
	inv "github.com/rezible/rezible/ent/investigation"
	invfvl "github.com/rezible/rezible/ent/investigationfindingversionlink"
	invhv "github.com/rezible/rezible/ent/investigationhypothesisversion"
	invui "github.com/rezible/rezible/ent/investigationuserinput"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
)

const (
	analysisToolDefaultPageSize  = 25
	analysisToolMaxPageSize      = 50
	analysisToolTextLimit        = 12000
	analysisToolDescriptionLimit = 240
	investigationIntroductionTag = "investigation-introduction"
	analysisToolTruncationMarker = "\n[truncated: complete tool result is limited to 12,000 characters]"
	introductionListLimit        = 25
	// introductionReadLimit is how many of the introduction's entities carry their first read.
	introductionReadLimit = 8
	// storedReadItemsPageSize is how many stored tool messages are loaded at a time to find earlier reads' items.
	storedReadItemsPageSize = 100
)

type investigationInvocation struct {
	investigationDependencies

	investigationID uuid.UUID
	sessionID       uuid.UUID
	turnID          uuid.UUID
	// attemptID is the turn attempt's claim, which every read and publication it makes is checked against.
	attemptID uuid.UUID

	hasAssignedQuestion bool
	// providerReadWindow is set from the situation when the introduction is built; nil without a situation.
	providerReadWindow *rezai.ProviderReadWindow
	// metricSources are the newest observations of the situation's sources that have a metric, such as its
	// alerts, listed in the introduction or not, by their source's knowledge entity ID. read_signal_metric is
	// offered only when there is one.
	metricSources map[uuid.UUID]rez.SituationObservationRef

	// signalMetricRefusals are this turn's refusals and rejections of an alert's metric read, by the alert's
	// knowledge entity ID; a further read of the alert is refused with the same error.
	signalMetricMu       sync.Mutex
	signalMetricRefusals map[uuid.UUID]error

	// readItems are the items of the session's provider reads by read ID, for citing them: this invocation's
	// reads as they run, and earlier reads once loadStoredReadItems has run.
	readItemsMu           sync.Mutex
	readItems             map[uuid.UUID]providerReadItems
	storedReadItemsLoaded bool
}

// providerReadItems are a read's items and the labels they all share.
type providerReadItems struct {
	labels map[string]string
	items  []rezai.ProviderReadItem
}

func (i *investigationInvocation) makeHooks(ctx context.Context, invCtx *agentInvocationContext) (*ai.Hooks, error) {
	hasQuestion, checkQuestionErr := i.checkHasAssignedQuestion(ctx)
	if checkQuestionErr != nil {
		return nil, fmt.Errorf("check assigned user question: %w", checkQuestionErr)
	}
	i.hasAssignedQuestion = hasQuestion

	wrapInvocationPrompt, wgErr := i.makeWrapGenerate(ctx, invCtx)
	if wgErr != nil {
		return nil, wgErr
	}

	return &ai.Hooks{
		WrapGenerate: wrapInvocationPrompt,
		Tools:        i.makeTools(),
	}, nil
}

func (i *investigationInvocation) makeWrapGenerate(ctx context.Context, invCtx *agentInvocationContext) (wrapGenerateFn, error) {
	var sessionInput rezai.InvestigationAgentSessionInput
	if decodeErr := json.Unmarshal(invCtx.Session.Input, &sessionInput); decodeErr != nil {
		return nil, fmt.Errorf("decode investigation session input: %w", decodeErr)
	}
	if validateErr := sessionInput.Validate(); validateErr != nil {
		return nil, fmt.Errorf("validate investigation session input: %w", validateErr)
	}

	introduction, introductionErr := i.makeIntroduction(ctx, sessionInput, invCtx.Input, invCtx.Turn.Sequence)
	if introductionErr != nil {
		return nil, fmt.Errorf("build investigation introduction: %w", introductionErr)
	}

	return makeSystemTextInjectorFn(investigationIntroductionTag, introduction), nil
}

func (i *investigationInvocation) makeIntroduction(
	ctx context.Context,
	sessInput rezai.InvestigationAgentSessionInput,
	turnInput *rez.AiAgentTurnInput,
	turnSequence int,
) (string, error) {
	sources := i.introduceSources(ctx)
	situation, situationErr := i.introduceSituation(ctx, sources.Changes.Available)
	if situationErr != nil {
		return "", situationErr
	}
	outputs, outputsErr := i.introduceOutputs(ctx)
	if outputsErr != nil {
		return "", outputsErr
	}
	readsUsed, countErr := i.providerReads.CountTurnProviderReads(ctx, i.turnID)
	if countErr != nil {
		return "", countErr
	}

	assignedWork := "Initial investigation"
	if turnSequence > 1 {
		assignedWork = "Continue the investigation"
		if turnInput != nil && turnInput.Message != nil {
			if messageText := strings.TrimSpace(turnInput.Message.Text()); messageText != "" {
				assignedWork = messageText
			}
		}
	}

	return rezai.FormatInvestigationAgentIntroduction(rezai.InvestigationAgentIntroduction{
		OriginalQuestion:        strings.TrimSpace(sessInput.Query),
		TurnStartedAt:           i.clock.Now().UTC(),
		AssignedWork:            assignedWork,
		HasAssignedUserQuestion: i.hasAssignedQuestion,
		Situation:               situation,
		Outputs:                 *outputs,
		ProviderReadWindow:      i.providerReadWindow,
		ProviderReadBudget:      rezai.ProviderReadBudget{Limit: rezai.MaxProviderReadsPerTurn, Used: readsUsed},
		Sources:                 *sources,
	})
}

// introduceSituation introduces the investigation's situation. An investigation several situations share
// is introduced through the newest one.
func (i *investigationInvocation) introduceSituation(ctx context.Context, changesAvailable bool) (*rezai.InvestigationSituation, error) {
	situation, getErr := i.situations.GetInvestigationSituation(ctx, i.investigationID)
	if getErr != nil {
		if ent.IsNotFound(getErr) {
			return nil, nil
		}
		return nil, fmt.Errorf("get investigation situation: %w", getErr)
	}
	i.providerReadWindow = &rezai.ProviderReadWindow{
		Start: situation.OpenedAt.Add(-rezai.ProviderReadLeadIn),
		End:   situation.ClosedAt,
	}
	introduced := &rezai.InvestigationSituation{
		Title:        situation.Title,
		Summary:      situation.Summary,
		OpenedAt:     situation.OpenedAt,
		ClosedAt:     situation.ClosedAt,
		Environment:  rezai.InvestigationEnvironment{Ref: i.formatRef(situation.EnvironmentID)},
		Observations: make([]rezai.InvestigationObservation, 0),
		Entities:     make([]rezai.InvestigationEntity, 0),
	}

	memberRefs := make([]rez.SituationObservationRef, len(situation.Edges.Observations))
	for index, member := range situation.Edges.Observations {
		memberRefs[index] = member.Ref()
	}
	envelopes, envelopesErr := i.situations.LoadObservationEnvelopes(ctx, memberRefs)
	if envelopesErr != nil {
		return nil, fmt.Errorf("load situation observation envelopes: %w", envelopesErr)
	}
	// Every source with a metric that the situation observes can be read, listed or not, from its newest
	// observation. A source is read by its knowledge entity, which is also its observations' ref.
	for _, newest := range situations.NewestBySource(envelopes) {
		if newest.HasMetric && newest.Source.EntityID != nil {
			i.metricSources[*newest.Source.EntityID] = newest.Ref
		}
	}

	// Only the most recently attached observations are listed.
	listed := slices.Clone(situation.Edges.Observations)
	slices.SortFunc(listed, func(a, b *ent.SituationObservation) int {
		return cmp.Or(b.AttachedAt.Compare(a.AttachedAt), strings.Compare(a.ID.String(), b.ID.String()))
	})
	listed = listed[:min(len(listed), introductionListLimit)]
	observations := make([]rez.SituationObservationEnvelope, 0, len(listed))
	for _, member := range listed {
		if envelope, found := envelopes[member.Ref()]; found {
			observations = append(observations, envelope)
		}
	}
	slices.SortFunc(observations, func(a, b rez.SituationObservationEnvelope) int {
		return cmp.Or(b.StartedAt.Compare(a.StartedAt), strings.Compare(a.Title, b.Title))
	})
	for _, observation := range observations {
		// Observations are not graph subjects, so the ref is their source's knowledge entity; an observation
		// whose source has none is listed without a ref.
		introducedObservation := rezai.InvestigationObservation{
			Name:       observation.Title,
			Severity:   string(observation.Severity),
			StartedAt:  observation.StartedAt,
			FinishedAt: observation.FinishedAt,
			Active:     observation.Active,
		}
		if observation.Source != nil && observation.Source.EntityID != nil {
			introducedObservation.Ref = i.formatRef(*observation.Source.EntityID)
		}
		if observation.Ref.Kind() == schematypes.SituationObservationKindWatchFinding {
			watch, watchErr := i.introduceWatch(ctx, observation.Ref)
			if watchErr != nil {
				return nil, watchErr
			}
			introducedObservation.Watch = watch
		}
		introduced.Observations = append(introduced.Observations, introducedObservation)
	}

	scopes, scopesErr := i.situations.LoadObservationScopes(ctx, memberRefs)
	if scopesErr != nil {
		return nil, fmt.Errorf("load situation observation scopes: %w", scopesErr)
	}
	if environment := situation.Edges.Environment; environment != nil {
		introduced.Environment.Name = limitedAnalysisDescription(environment.DisplayName)
	}
	observedSegments := situations.ObservedSegments(scopes, envelopes)
	runtimeEntities := situations.RuntimeEntities(scopes)
	entities := make([]*ent.KnowledgeEntity, 0, len(runtimeEntities))
	for _, member := range runtimeEntities {
		entities = append(entities, member.Entity)
	}
	slices.SortFunc(entities, func(a, b *ent.KnowledgeEntity) int {
		return cmp.Or(strings.Compare(a.State.DisplayName, b.State.DisplayName), strings.Compare(a.ID.String(), b.ID.String()))
	})
	entities = entities[:min(len(entities), introductionListLimit)]
	matches, matchesErr := i.unconfirmedServiceMatches(ctx, entities)
	if matchesErr != nil {
		return nil, matchesErr
	}
	for index, entity := range entities {
		introducedEntity := rezai.InvestigationEntity{
			Ref:      i.formatRef(entity.ID),
			Name:     limitedAnalysisDescription(entity.State.DisplayName),
			Category: entity.Category.String(),
			Kind:     entity.Kind,
		}
		for _, match := range matches[entity.ID] {
			introducedEntity.UnconfirmedMatches = append(introducedEntity.UnconfirmedMatches, rezai.InvestigationUnconfirmedMatch{
				Ref:   i.formatRef(match.Entity.ID),
				Value: limitedAnalysisDescription(match.Value),
			})
		}
		if index < introductionReadLimit {
			envScope := rez.EnvironmentScope{EnvironmentID: situation.EnvironmentID, SegmentIDs: observedSegments[entity.ID]}
			if readErr := i.introduceEntityReads(ctx, entity, envScope, changesAvailable, &introducedEntity); readErr != nil {
				return nil, readErr
			}
		}
		introduced.Entities = append(introduced.Entities, introducedEntity)
	}
	return introduced, nil
}

// introducedWatchRecoveryBuckets is the most recovery buckets of a watch introduced.
const introducedWatchRecoveryBuckets = 24

// introduceWatch introduces the watch of a watch finding: its baseline rate and reads, and its evaluation
// and newest recovery buckets, each assessed one with the read it came from. Assessed buckets were read
// successfully, so their reads can be cited through the situation's finding.
func (i *investigationInvocation) introduceWatch(ctx context.Context, ref rez.SituationObservationRef) (*rezai.InvestigationWatch, error) {
	observations, loadErr := i.situations.LoadObservations(ctx, []rez.SituationObservationRef{ref}, rez.LoadSituationObservationsOptions{})
	if loadErr != nil {
		return nil, fmt.Errorf("load watch finding: %w", loadErr)
	}
	facts := observations[ref].WatchFinding
	if facts == nil {
		return nil, nil
	}
	detail, detailErr := i.watches.GetWatch(ctx, facts.WatchID)
	if detailErr != nil {
		return nil, fmt.Errorf("get watch: %w", detailErr)
	}
	watch := detail.Watch
	introduced := &rezai.InvestigationWatch{
		DeploymentAt:      watch.EvalStart.UTC(),
		BaselineErrorRate: facts.BaselineErrorRate,
		BaselineReadRefs:  []string{},
		ConfirmedAt:       facts.ConfirmedAt.UTC(),
		Status:            string(facts.Status),
		Buckets:           []rezai.InvestigationWatchCheckResult{},
	}
	var recovery []rezai.InvestigationWatchCheckResult
	judged := watches.JudgeErrorRatio(watch.Check.Thresholds(), watch.EvalEnd, watch.Edges.CheckResults)
	for index, bucket := range judged.Results {
		judgment := judged.Judgments[index]
		readRef := ""
		if judgment.Status.Assessed() && bucket.ProviderReadID != nil {
			readRef = i.formatRef(*bucket.ProviderReadID)
		}
		if bucket.Phase == wcr.PhaseBaseline {
			if readRef != "" && !slices.Contains(introduced.BaselineReadRefs, readRef) {
				introduced.BaselineReadRefs = append(introduced.BaselineReadRefs, readRef)
			}
			continue
		}
		// An evaluation bucket past the final end, read before an earlier finish was known, is not evidence.
		if !judgment.InWindow {
			continue
		}
		introducedBucket := rezai.InvestigationWatchCheckResult{
			Phase:           string(bucket.Phase),
			Start:           bucket.BucketStart.UTC(),
			Status:          string(judgment.Status),
			Reason:          string(judgment.Reason),
			ProviderReadRef: readRef,
		}
		if values := watches.ErrorRatioValues(bucket); values != nil {
			introducedBucket.Requests = &values.Requests
			introducedBucket.Errors = &values.Errors
			introducedBucket.ErrorRate = values.ErrorRate
		}
		if bucket.Phase == wcr.PhaseRecovery {
			recovery = append(recovery, introducedBucket)
			continue
		}
		introduced.Buckets = append(introduced.Buckets, introducedBucket)
	}
	if len(recovery) > introducedWatchRecoveryBuckets {
		recovery = recovery[len(recovery)-introducedWatchRecoveryBuckets:]
		introduced.BucketsCut = true
	}
	introduced.Buckets = append(introduced.Buckets, recovery...)
	return introduced, nil
}

// introduceEntityReads adds what read_entity returns for the entity's first page and, for a service when changes
// can be read, what list_changes returns over the provider read window compared with the environment scope it
// was observed in.
func (i *investigationInvocation) introduceEntityReads(ctx context.Context, entity *ent.KnowledgeEntity, envScope rez.EnvironmentScope, changesAvailable bool, introduced *rezai.InvestigationEntity) error {
	read, readErr := i.readEntity(ctx, rezai.ReadEntityArgs{Ref: introduced.Ref})
	if readErr != nil {
		return fmt.Errorf("read situation entity: %w", readErr)
	}
	introduced.Read, introduced.ReadHasMore = read.Text, read.HasMore

	isService := knowledgegraph.IsService(entity.Category, entity.Kind)
	if !isService || !changesAvailable {
		return nil
	}
	end := i.clock.Now().UTC()
	if i.providerReadWindow.End != nil {
		end = *i.providerReadWindow.End
	}
	start := i.providerReadWindow.Start
	if earliest := end.Add(-rez.MaxServiceChangesWindow); start.Before(earliest) {
		start = earliest
	}
	changesArgs := rezai.ListChangesArgs{
		Service:     introduced.Ref,
		Start:       start.Format(time.RFC3339Nano),
		End:         end.Format(time.RFC3339Nano),
		Environment: i.formatRef(envScope.EnvironmentID),
		Segments:    i.formatSegmentRefs(envScope.SegmentIDs),
	}
	changes, changesErr := i.listChanges(ctx, changesArgs)
	if changesErr != nil {
		return fmt.Errorf("list situation service changes: %w", changesErr)
	}
	introduced.Changes = changes.Text
	return nil
}

// unconfirmedServiceMatches returns the pending proposals naming each of the entities that is a service.
func (i *investigationInvocation) unconfirmedServiceMatches(ctx context.Context, entities []*ent.KnowledgeEntity) (map[uuid.UUID][]rez.UnconfirmedMatch, error) {
	var serviceIDs []uuid.UUID
	for _, entity := range entities {
		if knowledgegraph.IsService(entity.Category, entity.Kind) {
			serviceIDs = append(serviceIDs, entity.ID)
		}
	}
	if len(serviceIDs) == 0 {
		return nil, nil
	}
	matches, matchesErr := i.proposals.ListUnconfirmedMatches(ctx, serviceIDs)
	if matchesErr != nil {
		return nil, fmt.Errorf("list unconfirmed matches: %w", matchesErr)
	}
	return matches, nil
}

func (i *investigationInvocation) introduceOutputs(ctx context.Context) (*rezai.InvestigationOutputs, error) {
	introduced := &rezai.InvestigationOutputs{}

	reportParams := rez.GetInvestigationReportParams{InvestigationID: i.investigationID}
	report, reportErr := i.outputs.GetInvestigationReport(ctx, reportParams)
	if reportErr != nil {
		return nil, fmt.Errorf("read investigation report: %w", reportErr)
	}
	if report != nil {
		result := i.reportToolResult(report)
		introduced.Report = &rezai.InvestigationReportSummary{
			VersionRef:  result.VersionRef,
			Summary:     result.Summary,
			CreatedAt:   result.CreatedAt,
			Provisional: result.Provisional,
		}
	}

	firstPage := ent.ListParams{Page: 1, PageSize: introductionListLimit}
	findingsParams := rez.ListInvestigationFindingsParams{ListParams: firstPage, InvestigationID: i.investigationID}
	findings, findingsErr := i.outputs.ListInvestigationFindings(ctx, findingsParams)
	if findingsErr != nil {
		return nil, fmt.Errorf("list investigation findings: %w", findingsErr)
	}
	introduced.Findings = make([]rezai.InvestigationFindingSummary, len(findings.Data))
	for fi, version := range findings.Data {
		result := i.findingToolResult(version)
		introduced.Findings[fi] = rezai.InvestigationFindingSummary{
			VersionRef: result.VersionRef,
			Key:        result.Key,
			Title:      result.Title,
			IsAnswer:   result.IsAnswer,
		}
	}
	if findings.Total > len(findings.Data) {
		introduced.FindingsTotal = findings.Total
	}

	hypothesesParams := rez.ListInvestigationHypothesesParams{ListParams: firstPage, InvestigationID: i.investigationID}
	hypotheses, hypothesesErr := i.outputs.ListInvestigationHypotheses(ctx, hypothesesParams)
	if hypothesesErr != nil {
		return nil, fmt.Errorf("list investigation hypotheses: %w", hypothesesErr)
	}
	introduced.Hypotheses = make([]rezai.InvestigationHypothesisSummary, len(hypotheses.Data))
	for hi, version := range hypotheses.Data {
		introduced.Hypotheses[hi] = rezai.InvestigationHypothesisSummary{
			VersionRef: i.formatRef(version.ID),
			Key:        version.Edges.Hypothesis.Key,
			Title:      version.Title,
			Status:     string(version.Status),
		}
	}
	if hypotheses.Total > len(hypotheses.Data) {
		introduced.HypothesesTotal = hypotheses.Total
	}

	return introduced, nil
}

func (i *investigationInvocation) makeTools() []ai.Tool {
	tools := []ai.Tool{
		makeDefinedTool(rezai.ReadEntityTool, i.readEntity),
		makeDefinedTool(rezai.ListEntityEvidenceTool, i.listEntityEvidence),
		makeDefinedTool(rezai.ReadEvidenceTool, i.readEvidence),
		makeDefinedTool(rezai.ReadInvestigationOutputTool, i.readOutput),
		makeDefinedTool(rezai.ListServicesTool, i.listServices),
		makeDefinedTool(rezai.ListChangesTool, i.listChanges),
		makeDefinedTool(rezai.RecallOperationalMemoryTool, i.recallOperationalMemory),
		makeDefinedTool(rezai.SearchLogsTool, i.searchLogs),
		makeDefinedTool(rezai.CountLogsTool, i.countLogs),
		makeDefinedTool(rezai.PublishInvestigationReportTool, i.publishReport),
		makeDefinedTool(rezai.PublishInvestigationFindingTool, i.publishFinding),
		makeDefinedTool(rezai.PublishInvestigationHypothesisTool, i.publishHypothesis),
	}
	if len(i.metricSources) > 0 {
		tools = append(tools, makeDefinedTool(rezai.ReadSignalMetricTool, i.readSignalMetric))
	}
	if i.hasAssignedQuestion {
		tools = append(tools, makeDefinedTool(rezai.PublishInvestigationAnswerTool, i.publishAnswer))
	}
	return tools
}

func (i *investigationInvocation) checkHasAssignedQuestion(ctx context.Context) (bool, error) {
	// Answer publication requires a persisted question assigned to this exact turn.
	// The original investigation query and queued questions do not qualify.
	_, lookupErr := i.investigations.LookupInvestigation(ctx,
		inv.ID(i.investigationID),
		inv.HasUserInputsWith(invui.AgentTurnID(i.turnID)),
	)
	if lookupErr != nil {
		if !ent.IsNotFound(lookupErr) {
			return false, fmt.Errorf("check assigned investigation question: %w", lookupErr)
		}
	}
	return lookupErr == nil, nil
}

func (i *investigationInvocation) readEntity(ctx context.Context, input rezai.ReadEntityArgs) (*rezai.TextToolResult, error) {
	entityID, resolveErr := i.resolveRef(input.Ref)
	if resolveErr != nil {
		return nil, fmt.Errorf("ref: %w", resolveErr)
	}
	page, pageErr := normalizeAnalysisPage(input.Page, input.PageSize)
	if pageErr != nil {
		return nil, pageErr
	}
	entity, entityErr := i.knowledge.GetEntity(ctx, entityID, rez.KnowledgeEntityExpand{LinkingAttributes: true})
	if entityErr != nil {
		return nil, fmt.Errorf("read entity: %w", entityErr)
	}
	relationshipsParams := rez.ListKnowledgeRelationshipsParams{
		ListParams:          page,
		EntityID:            entityID,
		NewestEvidenceFirst: true,
		Expand:              rez.KnowledgeRelationshipExpand{Endpoints: true},
	}
	relationships, relationshipsErr := i.knowledge.ListRelationships(ctx, relationshipsParams)
	if relationshipsErr != nil {
		return nil, fmt.Errorf("list entity relationships: %w", relationshipsErr)
	}
	aliases := slices.Clone(entity.Edges.Aliases)
	for _, relationship := range relationships.Data {
		aliases = append(aliases, relationship.Edges.Aliases...)
	}
	evidence, evidenceErr := i.summarizeAliasEvidence(ctx, aliases)
	if evidenceErr != nil {
		return nil, fmt.Errorf("summarize entity and relationship evidence: %w", evidenceErr)
	}
	now := i.clock.Now()
	lines := []string{i.renderEntityLine(entity)}
	if entity.MergedIntoID != nil {
		lines = append(lines, "merged_into="+i.formatRef(*entity.MergedIntoID))
	}
	if entity.WithdrawnAt != nil {
		lines = append(lines, "withdrawn="+entity.WithdrawnAt.UTC().Format(time.RFC3339Nano))
	}
	if knowledgegraph.IsStale(entity.ExpiresAt, now) {
		lines = append(lines, "stale=true")
	}
	if entity.LastObservedAt != nil {
		lines = append(lines, "last_observed="+entity.LastObservedAt.UTC().Format(time.RFC3339Nano))
	}
	structureLines, structureErr := i.renderStructure(ctx, entity)
	if structureErr != nil {
		return nil, structureErr
	}
	lines = append(lines, structureLines...)
	if description := limitedAnalysisDescription(entity.State.Description); description != "" {
		lines = append(lines, "description="+description)
	}
	if entity.StateEffectiveAt != nil {
		lines = append(lines, "state_effective_at="+entity.StateEffectiveAt.UTC().Format(time.RFC3339Nano))
	}
	if len(entity.State.Properties) > 0 {
		properties, marshalErr := json.Marshal(entity.State.Properties)
		if marshalErr != nil {
			return nil, fmt.Errorf("encode entity properties: %w", marshalErr)
		}
		lines = append(lines, "properties="+string(properties))
	}
	for _, attribute := range entity.Edges.LinkingAttributes {
		lines = append(lines, "linking_attribute "+attribute.Attribute+"="+attribute.Value)
	}
	for _, alias := range entity.Edges.Aliases {
		line := fmt.Sprintf("alias %s resource_ref=%s", i.aliasSource(alias), alias.ProviderResourceRef)
		if summary, ok := evidence[alias.ID]; ok {
			line += " latest_evidence_at=" + summary.LatestAt.UTC().Format(time.RFC3339Nano)
		}
		if knowledgegraph.IsStale(alias.ExpiresAt, now) {
			line += " stale=true"
		}
		lines = append(lines, line)
	}
	for _, relationship := range relationships.Data {
		var relationshipEvidence rez.KnowledgeEvidenceSummary
		for _, alias := range relationship.Edges.Aliases {
			if summary, ok := evidence[alias.ID]; ok {
				i.addEvidenceSummary(&relationshipEvidence, summary)
			}
		}
		line := i.renderRelationshipLine(entity.ID, relationship) + " " + i.renderEvidenceSummary(relationshipEvidence)
		if len(relationship.State.Properties) > 0 {
			properties, marshalErr := json.Marshal(relationship.State.Properties)
			if marshalErr != nil {
				return nil, fmt.Errorf("encode relationship properties: %w", marshalErr)
			}
			line += " properties=" + string(properties)
		}
		lines = append(lines, line)
	}
	// Learnings are the entity's, not its relationships', so only the first page lists them.
	if page.Page == 1 {
		learningLines, learningsErr := i.renderEntityLearnings(ctx, entity.ID)
		if learningsErr != nil {
			return nil, learningsErr
		}
		lines = append(lines, learningLines...)
	}
	countLine, countErr := i.renderRecentChangesCount(ctx, entity, now)
	if countErr != nil {
		return nil, countErr
	}
	if countLine != "" {
		lines = append(lines, countLine)
	}

	return i.textPageResult(strings.Join(lines, "\n"), page, relationships.Total, len(relationships.Data)), nil
}

// readEntityChangesLimit is how many recent change points read_entity counts before it shows the count as cut.
const readEntityChangesLimit = 20

// renderRecentChangesCount counts a service's deployments, or a repository's merged proposals, in the last seven
// days up to now, so a future-dated change is not counted. Other entities have no count.
func (i *investigationInvocation) renderRecentChangesCount(ctx context.Context, entity *ent.KnowledgeEntity, now time.Time) (string, error) {
	from := now.Add(-7 * 24 * time.Hour)
	label, count, cut := "", 0, false
	switch {
	case knowledgegraph.IsService(entity.Category, entity.Kind):
		label = "deployments_7d"
		params := rez.ListChangePointsParams{
			EntityID:      entity.ID,
			Kind:          projections.KindDeployment,
			Roles:         []string{projections.RoleChangedSubject},
			From:          from,
			FromInclusive: true,
			To:            now,
			ToInclusive:   true,
			Limit:         readEntityChangesLimit,
		}
		points, listErr := i.changePoints.ListChangePoints(ctx, params)
		if listErr != nil {
			return "", fmt.Errorf("count %s: %w", label, listErr)
		}
		count, cut = len(points.ChangePoints), points.Cut
	case entity.Category == kne.CategoryCode && entity.Kind == knowledgegraph.EntityKindRepository:
		label = "merged_changes_7d"
		params := rez.CountMergedProposalsParams{
			RepositoryEntityID: entity.ID,
			From:               from,
			To:                 now,
			Limit:              readEntityChangesLimit,
		}
		merged, more, countErr := i.changes.CountMergedProposals(ctx, params)
		if countErr != nil {
			return "", fmt.Errorf("count %s: %w", label, countErr)
		}
		count, cut = merged, more
	default:
		return "", nil
	}
	suffix := ""
	if cut {
		suffix = "+"
	}
	return fmt.Sprintf("%s=%d%s (use list_changes)", label, count, suffix), nil
}

// addEvidenceSummary adds one alias's evidence to a subject's, which may span several aliases.
func (i *investigationInvocation) addEvidenceSummary(total *rez.KnowledgeEvidenceSummary, alias *rez.KnowledgeEvidenceSummary) {
	if total.Count == 0 || alias.EarliestAt.Before(total.EarliestAt) {
		total.EarliestAt = alias.EarliestAt
	}
	if total.Count == 0 || alias.LatestAt.After(total.LatestAt) {
		total.LatestAt, total.LatestID, total.LatestState = alias.LatestAt, alias.LatestID, alias.LatestState
	}
	total.Count += alias.Count
}

// summarizeAliasEvidence summarizes the evidence on each alias, by alias ID.
func (i *investigationInvocation) summarizeAliasEvidence(ctx context.Context, aliases []*ent.KnowledgeSubjectAlias) (map[uuid.UUID]*rez.KnowledgeEvidenceSummary, error) {
	aliasIDs := make([]uuid.UUID, len(aliases))
	for index, alias := range aliases {
		aliasIDs[index] = alias.ID
	}
	params := rez.SummarizeKnowledgeEvidenceParams{
		PageSize: len(aliasIDs),
		AliasIDs: aliasIDs,
	}
	summaries, summarizeErr := i.knowledge.SummarizeEvidence(ctx, params)
	if summarizeErr != nil {
		return nil, summarizeErr
	}
	byAlias := make(map[uuid.UUID]*rez.KnowledgeEvidenceSummary, len(summaries.Data))
	for _, summary := range summaries.Data {
		byAlias[summary.SubjectAliasID] = summary
	}
	return byAlias, nil
}

func (i *investigationInvocation) listEntityEvidence(ctx context.Context, input rezai.ListEntityEvidenceArgs) (*rezai.TextToolResult, error) {
	entityID, resolveErr := i.resolveRef(input.Ref)
	if resolveErr != nil {
		return nil, fmt.Errorf("ref: %w", resolveErr)
	}
	page, pageErr := normalizeAnalysisPage(input.Page, input.PageSize)
	if pageErr != nil {
		return nil, pageErr
	}
	start, startErr := i.parseOptionalTime("start", input.Start)
	if startErr != nil {
		return nil, startErr
	}
	end, endErr := i.parseOptionalTime("end", input.End)
	if endErr != nil {
		return nil, endErr
	}
	params := rez.SummarizeKnowledgeEvidenceParams{
		ListParams:  page,
		EntityID:    entityID,
		Start:       start,
		End:         end,
		ByAssertion: true,
		Expand:      rez.KnowledgeEvidenceSummaryExpand{Alias: true},
	}
	summaries, summarizeErr := i.knowledge.SummarizeEvidence(ctx, params)
	if summarizeErr != nil {
		return nil, fmt.Errorf("summarize entity evidence: %w", summarizeErr)
	}

	lines := make([]string, 0, len(summaries.Data))
	for _, summary := range summaries.Data {
		subject := "entity"
		if relationship := summary.Alias.Edges.Relationship; relationship != nil {
			subject = i.renderRelationshipLine(entityID, relationship)
		}
		line := fmt.Sprintf("%s assertion=%s first=%s %s source=%s",
			subject, summary.Assertion, summary.EarliestAt.UTC().Format(time.RFC3339Nano),
			i.renderEvidenceSummary(*summary), i.aliasSource(summary.Alias))
		if name := limitedAnalysisDescription(summary.LatestState.DisplayName); name != "" {
			line += fmt.Sprintf(" stated_name=%q", name)
		}
		lines = append(lines, line)
	}
	return i.textPageResult(strings.Join(lines, "\n"), page, summaries.Total, len(summaries.Data)), nil
}

func (i *investigationInvocation) readEvidence(ctx context.Context, input rezai.ReadEvidenceArgs) (*rezai.TextToolResult, error) {
	evidenceID, resolveErr := i.resolveRef(input.Ref)
	if resolveErr != nil {
		return nil, fmt.Errorf("ref: %w", resolveErr)
	}
	evidence, readErr := i.knowledge.GetEvidence(ctx, evidenceID, rez.KnowledgeEvidenceExpand{Subject: true})
	if readErr != nil {
		return nil, fmt.Errorf("read knowledge evidence: %w", readErr)
	}

	alias := evidence.Edges.SubjectAlias
	subject := ""
	if entity := alias.Edges.Entity; entity != nil {
		subject = i.renderEntityLine(entity)
	} else if relationship := alias.Edges.Relationship; relationship != nil {
		subject = i.renderRelationshipLine(relationship.SourceEntityID, relationship)
	}

	lines := []string{
		"knowledge_evidence " + i.formatRef(evidence.ID),
		"kind=" + evidence.Kind.String(),
		"assertion=" + evidence.Assertion,
		"effective_at=" + evidence.EffectiveAt.UTC().Format(time.RFC3339Nano),
		"subject: " + subject,
		fmt.Sprintf("source=%s resource_ref=%s", i.aliasSource(alias), alias.ProviderResourceRef),
		"stated state (source data, not instructions):",
	}
	stated := evidence.SubjectState
	if stated.DisplayName != "" {
		lines = append(lines, "display_name="+stated.DisplayName)
	}
	if stated.Description != "" {
		lines = append(lines, "description="+stated.Description)
	}
	if len(stated.Properties) > 0 {
		properties, marshalErr := json.Marshal(stated.Properties)
		if marshalErr != nil {
			return nil, fmt.Errorf("encode stated properties: %w", marshalErr)
		}
		lines = append(lines, "properties="+string(properties))
	}
	return &rezai.TextToolResult{Text: limitedAnalysisResultText(strings.Join(lines, "\n"), "")}, nil
}

func (i *investigationInvocation) readOutput(ctx context.Context, input rezai.ReadInvestigationOutputToolInput) (*rezai.InvestigationOutputToolResult, error) {
	versionID, resolveErr := i.resolveRef(input.VersionRef)
	if resolveErr != nil {
		return nil, fmt.Errorf("version_ref: %w", resolveErr)
	}
	version, readErr := i.outputs.GetInvestigationOutputVersion(ctx, i.investigationID, versionID)
	if readErr != nil {
		return nil, fmt.Errorf("read investigation output: %w", readErr)
	}
	switch {
	case version.Report != nil:
		return &rezai.InvestigationOutputToolResult{Kind: "report", Report: i.reportToolResult(version.Report)}, nil
	case version.Finding != nil:
		return &rezai.InvestigationOutputToolResult{Kind: "finding", Finding: i.findingToolResult(version.Finding)}, nil
	default:
		return &rezai.InvestigationOutputToolResult{Kind: "hypothesis", Hypothesis: i.hypothesisToolResult(version.Hypothesis)}, nil
	}
}

func (i *investigationInvocation) publishReport(ctx context.Context, input rezai.PublishInvestigationReportToolInput) (*rezai.InvestigationReportToolResult, error) {
	evidenceIDs, citedItems, resolveErr := i.resolveEvidenceRefs(ctx, input.EvidenceRefs)
	if resolveErr != nil {
		return nil, fmt.Errorf("evidence_refs: %w", resolveErr)
	}
	nextChecks := make([]schematypes.InvestigationNextCheck, len(input.NextChecks))
	for index, check := range input.NextChecks {
		nextChecks[index] = schematypes.InvestigationNextCheck{Check: check.Check, Reason: check.Reason}
	}
	params := rez.PublishInvestigationReportParams{
		Text:        input.Text,
		Summary:     input.Summary,
		EvidenceIDs: evidenceIDs,
		CitedItems:  citedItems,
		NextChecks:  nextChecks,
	}
	scope := i.publicationScope()
	result, publishErr := i.outputs.PublishInvestigationReport(ctx, scope, params)
	if publishErr != nil {
		return nil, fmt.Errorf("publish investigation report: %w", publishErr)
	}
	return i.reportToolResult(result), nil
}

func (i *investigationInvocation) publishFinding(ctx context.Context, input rezai.PublishInvestigationFindingToolInput) (*rezai.InvestigationFindingVersionToolResult, error) {
	evidenceIDs, citedItems, resolveErr := i.resolveEvidenceRefs(ctx, input.EvidenceRefs)
	if resolveErr != nil {
		return nil, fmt.Errorf("evidence_refs: %w", resolveErr)
	}
	findingReferences, referencesErr := i.findingVersionReferences(input.FindingReferences)
	if referencesErr != nil {
		return nil, referencesErr
	}
	params := rez.PublishInvestigationFindingParams{
		Key:               input.Key,
		Title:             input.Title,
		Body:              input.Body,
		EvidenceIDs:       evidenceIDs,
		CitedItems:        citedItems,
		FindingReferences: findingReferences,
	}
	scope := i.publicationScope()
	result, publishErr := i.outputs.PublishInvestigationFinding(ctx, scope, params)
	if publishErr != nil {
		return nil, fmt.Errorf("publish investigation finding: %w", publishErr)
	}
	return i.findingToolResult(result), nil
}

func (i *investigationInvocation) publishAnswer(ctx context.Context, input rezai.PublishInvestigationAnswerToolInput) (*rezai.InvestigationFindingVersionToolResult, error) {
	evidenceIDs, citedItems, resolveErr := i.resolveEvidenceRefs(ctx, input.EvidenceRefs)
	if resolveErr != nil {
		return nil, fmt.Errorf("evidence_refs: %w", resolveErr)
	}
	findingReferences, referencesErr := i.findingVersionReferences(input.FindingReferences)
	if referencesErr != nil {
		return nil, referencesErr
	}
	params := rez.PublishInvestigationAnswerParams{
		Title:             input.Title,
		Body:              input.Body,
		EvidenceIDs:       evidenceIDs,
		CitedItems:        citedItems,
		FindingReferences: findingReferences,
	}
	scope := i.publicationScope()
	result, publishErr := i.outputs.PublishInvestigationAnswer(ctx, scope, params)
	if publishErr != nil {
		return nil, fmt.Errorf("publish investigation answer: %w", publishErr)
	}
	return i.findingToolResult(result), nil
}

func (i *investigationInvocation) publishHypothesis(ctx context.Context, input rezai.PublishInvestigationHypothesisToolInput) (*rezai.InvestigationHypothesisVersionToolResult, error) {
	evidenceIDs, citedItems, resolveErr := i.resolveEvidenceRefs(ctx, input.EvidenceRefs)
	if resolveErr != nil {
		return nil, fmt.Errorf("evidence_refs: %w", resolveErr)
	}
	status := strings.TrimSpace(input.Status)
	if status != "open" && status != "supported" && status != "disproven" && status != "inconclusive" {
		return nil, fmt.Errorf("%w: status must be open, supported, disproven, or inconclusive", errs.ErrInvalidInput)
	}
	params := rez.PublishInvestigationHypothesisParams{
		Key:           input.Key,
		Title:         input.Title,
		Justification: input.Justification,
		Status:        invhv.Status(status),
		EvidenceIDs:   evidenceIDs,
		CitedItems:    citedItems,
	}
	scope := i.publicationScope()
	result, publishErr := i.outputs.PublishInvestigationHypothesis(ctx, scope, params)
	if publishErr != nil {
		return nil, fmt.Errorf("publish investigation hypothesis: %w", publishErr)
	}
	return i.hypothesisToolResult(result), nil
}

// publicationScope is where this attempt publishes: its investigation, under its turn's claim.
func (i *investigationInvocation) publicationScope() rez.InvestigationPublicationScope {
	return rez.InvestigationPublicationScope{
		InvestigationID:    i.investigationID,
		AgentTurnID:        i.turnID,
		AgentTurnAttemptID: i.attemptID,
	}
}

func (i *investigationInvocation) findingVersionReferences(inputs []rezai.InvestigationFindingReferenceInput) ([]rez.InvestigationFindingVersionReference, error) {
	references := make([]rez.InvestigationFindingVersionReference, 0, len(inputs))
	for index, input := range inputs {
		versionID, resolveErr := i.resolveRef(input.VersionRef)
		if resolveErr != nil {
			return nil, fmt.Errorf("finding_references[%d].version_ref: %w", index, resolveErr)
		}
		relation := invfvl.Relation(input.Relation)
		switch relation {
		case invfvl.RelationSupports, invfvl.RelationContradicts, invfvl.RelationInvalidates:
		default:
			return nil, fmt.Errorf("%w: relation must be supports, contradicts, or invalidates", errs.ErrInvalidInput)
		}
		references = append(references, rez.InvestigationFindingVersionReference{VersionID: versionID, Relation: relation})
	}
	return references, nil
}

func (i *investigationInvocation) reportToolResult(report *ent.InvestigationReport) *rezai.InvestigationReportToolResult {
	if report == nil {
		return nil
	}
	turnStatus := report.Edges.AgentTurn.Status
	result := &rezai.InvestigationReportToolResult{
		VersionRef:   i.formatRef(report.ID),
		Text:         report.Text,
		Summary:      report.Summary,
		EvidenceRefs: i.formatRefs(ent.InvestigationOutputReferences(report.Edges.OutputReferences).CitedIDs()),
		TurnStatus:   string(turnStatus),
		Provisional:  turnStatus != at.StatusCompleted,
		CreatedAt:    report.CreatedAt,
	}
	for _, check := range report.NextChecks {
		result.NextChecks = append(result.NextChecks, rezai.InvestigationNextCheck{Check: check.Check, Reason: check.Reason})
	}
	return result
}

func (i *investigationInvocation) findingToolResult(version *ent.InvestigationFindingVersion) *rezai.InvestigationFindingVersionToolResult {
	if version == nil {
		return nil
	}
	finding := version.Edges.Finding
	key := finding.Key
	isAnswer := finding.UserInputID != nil
	if isAnswer {
		key = ""
	}
	findingReferences := make([]rezai.InvestigationFindingReference, 0, len(version.Edges.OutgoingLinks))
	for _, link := range version.Edges.OutgoingLinks {
		findingReferences = append(findingReferences, rezai.InvestigationFindingReference{
			VersionRef: i.formatRef(link.TargetVersionID),
			Relation:   string(link.Relation),
		})
	}
	turnStatus := version.Edges.AgentTurn.Status
	return &rezai.InvestigationFindingVersionToolResult{
		VersionRef:               i.formatRef(version.ID),
		Key:                      key,
		IsAnswer:                 isAnswer,
		Title:                    version.Title,
		Body:                     version.Body,
		EvidenceRefs:             i.formatRefs(ent.InvestigationOutputReferences(version.Edges.OutputReferences).CitedIDs()),
		FindingReferences:        findingReferences,
		InvalidatedByVersionRefs: i.formatRefs(version.InvalidatedByVersionIDs()),
		TurnStatus:               string(turnStatus),
		Provisional:              turnStatus == at.StatusRunning,
		CreatedAt:                version.CreatedAt,
	}
}

func (i *investigationInvocation) hypothesisToolResult(version *ent.InvestigationHypothesisVersion) *rezai.InvestigationHypothesisVersionToolResult {
	if version == nil {
		return nil
	}
	turnStatus := version.Edges.AgentTurn.Status
	return &rezai.InvestigationHypothesisVersionToolResult{
		VersionRef:    i.formatRef(version.ID),
		Key:           version.Edges.Hypothesis.Key,
		Title:         version.Title,
		Justification: version.Justification,
		Status:        string(version.Status),
		EvidenceRefs:  i.formatRefs(ent.InvestigationOutputReferences(version.Edges.OutputReferences).CitedIDs()),
		TurnStatus:    string(turnStatus),
		Provisional:   turnStatus == at.StatusRunning,
		CreatedAt:     version.CreatedAt,
	}
}

// renderStructure renders the entity's ancestry, outermost first, the contains claim chosen as its parent with the
// providers claiming it, and the contains claims not chosen. The entity is read with its parent claim.
func (i *investigationInvocation) renderStructure(ctx context.Context, entity *ent.KnowledgeEntity) ([]string, error) {
	entityID := entity.ID
	ids := []uuid.UUID{entityID}
	ancestors, ancestorsErr := i.knowledge.ListAncestors(ctx, ids)
	if ancestorsErr != nil {
		return nil, fmt.Errorf("list ancestors: %w", ancestorsErr)
	}
	claims, claimsErr := i.knowledge.ListParentClaims(ctx, ids)
	if claimsErr != nil {
		return nil, fmt.Errorf("list other parent claims: %w", claimsErr)
	}
	var lines []string
	if chain := ancestors[entityID]; len(chain) > 0 {
		names := make([]string, len(chain))
		for index, ancestor := range chain {
			names[len(chain)-1-index] = i.renderEntityName(ancestor)
		}
		lines = append(lines, "ancestors="+strings.Join(names, " > "))
	}
	if claim := entity.ParentClaim(); claim != nil {
		lines = append(lines, fmt.Sprintf("parent_claim %s providers=%s", i.formatRef(claim.ID),
			strings.Join(knowledgegraph.ClaimProviders(claim), ",")))
	}
	for _, claim := range claims[entityID] {
		lines = append(lines, fmt.Sprintf("other_parent_claim %s providers=%s",
			i.renderEntityName(claim.Edges.SourceEntity), strings.Join(knowledgegraph.ClaimProviders(claim), ",")))
	}
	return lines, nil
}

// renderEntityName renders the entity's ref and name.
func (i *investigationInvocation) renderEntityName(entity *ent.KnowledgeEntity) string {
	rendered := i.formatRef(entity.ID)
	if name := limitedAnalysisDescription(entity.State.DisplayName); name != "" {
		rendered += " " + name
	}
	return rendered
}

func (i *investigationInvocation) renderEntityLine(entity *ent.KnowledgeEntity) string {
	return "entity " + i.renderEntityRef(entity)
}

// renderEntityRef renders the entity's ref, name, category and kind.
func (i *investigationInvocation) renderEntityRef(entity *ent.KnowledgeEntity) string {
	return i.renderEntityName(entity) + " [" + entity.Category.String() + "/" + entity.Kind + "]"
}

// renderRelationshipLine describes the relationship from the viewpoint of one of its endpoints.
func (i *investigationInvocation) renderRelationshipLine(viewpointID uuid.UUID, relationship *ent.KnowledgeRelationship) string {
	direction, other := "outgoing", relationship.Edges.TargetEntity
	if relationship.SourceEntityID != viewpointID {
		direction, other = "incoming", relationship.Edges.SourceEntity
	}
	spec := knowledgegraph.PredicateSpecOf(relationship.Predicate)
	return fmt.Sprintf("relationship %s %s direction=%s other=%s family=%s dependency=%s",
		i.formatRef(relationship.ID), relationship.Predicate, direction, i.renderEntityRef(other),
		spec.Family, i.dependencyWord(spec.Dependency, direction == "outgoing"))
}

// dependencyWord states a relationship's dependency relative to the entity read, which is its source when
// outgoing.
func (i *investigationInvocation) dependencyWord(dependency knowledgegraph.Dependency, outgoing bool) string {
	switch dependency {
	case knowledgegraph.DependencySourceOnTarget, knowledgegraph.DependencyTargetOnSource:
		if outgoing == (dependency == knowledgegraph.DependencySourceOnTarget) {
			return "this_depends_on_other"
		}
		return "other_depends_on_this"
	case knowledgegraph.DependencyMutual:
		return "mutual"
	default:
		return "none"
	}
}

func (i *investigationInvocation) renderEvidenceSummary(summary rez.KnowledgeEvidenceSummary) string {
	if summary.Count == 0 {
		return "evidence=0"
	}
	return fmt.Sprintf("evidence=%d latest=%s latest_evidence=%s",
		summary.Count,
		summary.LatestAt.UTC().Format(time.RFC3339Nano),
		i.formatRef(summary.LatestID),
	)
}

func (i *investigationInvocation) parseOptionalTime(name, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	parsed, parseErr := time.Parse(time.RFC3339, value)
	if parseErr != nil {
		return time.Time{}, fmt.Errorf("%w: %s must be an RFC 3339 time", errs.ErrInvalidInput, name)
	}
	return parsed, nil
}

func (i *investigationInvocation) aliasSource(alias *ent.KnowledgeSubjectAlias) string {
	return alias.Provider + "/" + alias.ProviderNamespace
}

func (i *investigationInvocation) textPageResult(text string, page ent.ListParams, total, returned int) *rezai.TextToolResult {
	if strings.TrimSpace(text) == "" {
		text = "No items found."
	}
	hasMore := false
	status := "has_more=false"
	offset := (page.Page - 1) * page.PageSize
	if offset+returned < total {
		status = fmt.Sprintf("has_more=true; request page=%d, page_size=%d to continue.", page.Page+1, page.PageSize)
		hasMore = true
	}
	return &rezai.TextToolResult{
		Text:     limitedAnalysisResultText(text, "\n"+status),
		Page:     page.Page,
		PageSize: page.PageSize,
		Total:    total,
		HasMore:  hasMore,
	}
}

// Refs currently use UUID strings; keep their representation at the tool boundary.
func (i *investigationInvocation) resolveRef(ref string) (uuid.UUID, error) {
	id, parseErr := uuid.Parse(ref)
	if parseErr != nil || id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%w: invalid reference; use a ref returned by a tool", errs.ErrInvalidInput)
	}
	return id, nil
}

// resolveEvidenceRefs resolves evidence refs to the IDs they cite. A <provider_read_ref>#<item ref> cites the
// read and names one of its items, with the read's shared labels merged in; an output may name up to
// rezai.MaxProviderReadHighlight items of one read.
func (i *investigationInvocation) resolveEvidenceRefs(ctx context.Context, refs []string) ([]uuid.UUID, map[uuid.UUID][]schematypes.ProviderReadItem, error) {
	ids := make([]uuid.UUID, len(refs))
	cited := make(map[uuid.UUID][]schematypes.ProviderReadItem)
	for index, ref := range refs {
		readRef, itemRef, isItem := strings.Cut(ref, "#")
		id, resolveErr := i.resolveRef(readRef)
		if resolveErr != nil {
			return nil, nil, fmt.Errorf("reference at index %d: %w", index, resolveErr)
		}
		ids[index] = id
		if !isItem {
			continue
		}
		item, itemErr := i.readItem(ctx, id, itemRef)
		if itemErr != nil {
			return nil, nil, fmt.Errorf("reference at index %d: %w", index, itemErr)
		}
		if len(cited[id]) == rezai.MaxProviderReadHighlight {
			return nil, nil, fmt.Errorf("%w: reference at index %d: at most %d items of one read can be cited", errs.ErrInvalidInput, index, rezai.MaxProviderReadHighlight)
		}
		cited[id] = append(cited[id], item)
	}
	return ids, cited, nil
}

func (i *investigationInvocation) keepReadItems(readID uuid.UUID, labels map[string]string, items []rezai.ProviderReadItem) {
	i.readItemsMu.Lock()
	defer i.readItemsMu.Unlock()
	i.readItems[readID] = providerReadItems{labels: labels, items: items}
}

// readItem returns the read's item, with the read's shared labels merged in. A read not made by this invocation
// is looked up in the session's stored messages.
func (i *investigationInvocation) readItem(ctx context.Context, readID uuid.UUID, itemRef string) (schematypes.ProviderReadItem, error) {
	// Held through the stored-message load so concurrent tool calls load it once per invocation and never see
	// the map half filled.
	i.readItemsMu.Lock()
	defer i.readItemsMu.Unlock()
	read, found := i.readItems[readID]
	if !found && !i.storedReadItemsLoaded {
		if loadErr := i.loadStoredReadItems(ctx); loadErr != nil {
			return schematypes.ProviderReadItem{}, loadErr
		}
		read, found = i.readItems[readID]
	}
	if !found {
		return schematypes.ProviderReadItem{}, fmt.Errorf("%w: %s is not a provider read of this investigation, so its items cannot be cited", errs.ErrInvalidInput, i.formatRef(readID))
	}
	for _, item := range read.items {
		if item.Ref != itemRef {
			continue
		}
		labels := make(map[string]string, len(read.labels)+len(item.Labels))
		maps.Copy(labels, read.labels)
		maps.Copy(labels, item.Labels)
		item.Labels = labels
		return item, nil
	}
	return schematypes.ProviderReadItem{}, fmt.Errorf("%w: provider read %s has no item %q", errs.ErrInvalidInput, i.formatRef(readID), itemRef)
}

// loadStoredReadItems keeps the items of the provider reads in the session's stored tool responses, from earlier
// turns and earlier attempts of this turn, without replacing reads already kept. The caller holds readItemsMu.
func (i *investigationInvocation) loadStoredReadItems(ctx context.Context) error {
	params := rez.ListAiAgentMessagesParams{
		ListParams: ent.ListParams{Page: 1, PageSize: storedReadItemsPageSize},
		Predicates: []predicate.AgentMessage{
			agtm.AgentSessionID(i.sessionID),
			agtm.RoleEQ(agtm.RoleTool),
		},
	}
	for {
		listed, listErr := i.sessions.ListAgentMessages(ctx, params)
		if listErr != nil {
			return fmt.Errorf("list session tool messages: %w", listErr)
		}
		for _, message := range listed.Data {
			for _, part := range message.Content {
				i.keepStoredReadItems(part)
			}
		}
		if len(listed.Data) == 0 || params.Page*params.PageSize >= listed.Total {
			break
		}
		params.Page++
	}
	i.storedReadItemsLoaded = true
	return nil
}

// keepStoredReadItems keeps the items of a stored search_logs, count_logs or read_signal_metric response. A
// response that does not decode to a read, such as a failed read's error, is skipped.
func (i *investigationInvocation) keepStoredReadItems(part *ai.Part) {
	if part == nil || !part.IsToolResponse() || part.ToolResponse == nil {
		return
	}
	encoded, encodeErr := json.Marshal(part.ToolResponse.Output)
	if encodeErr != nil {
		return
	}
	var readRef string
	var read providerReadItems
	switch part.ToolResponse.Name {
	case rezai.SearchLogsTool.Name():
		var result rezai.SearchLogsToolResult
		if json.Unmarshal(encoded, &result) != nil {
			return
		}
		readRef, read = result.ProviderReadRef, providerReadItems{labels: result.Labels, items: result.Items}
	case rezai.CountLogsTool.Name():
		var result rezai.CountLogsToolResult
		if json.Unmarshal(encoded, &result) != nil {
			return
		}
		readRef, read = result.ProviderReadRef, providerReadItems{items: result.Items}
	case rezai.ReadSignalMetricTool.Name():
		var result rezai.ReadSignalMetricToolResult
		if json.Unmarshal(encoded, &result) != nil {
			return
		}
		readRef, read = result.ProviderReadRef, providerReadItems{items: signalMetricItems(result.Series)}
	default:
		return
	}
	readID, parseErr := uuid.Parse(readRef)
	if parseErr != nil || readID == uuid.Nil {
		return
	}
	if _, kept := i.readItems[readID]; !kept {
		i.readItems[readID] = read
	}
}

func (i *investigationInvocation) formatRef(id uuid.UUID) string {
	return id.String()
}

func (i *investigationInvocation) formatRefs(ids []uuid.UUID) []string {
	refs := make([]string, len(ids))
	for index, id := range ids {
		refs[index] = i.formatRef(id)
	}
	return refs
}

var analysisPageErr = fmt.Errorf("%w: page and page_size must be non-negative and page_size must not exceed %d", errs.ErrInvalidInput, analysisToolMaxPageSize)

func normalizeAnalysisPage(page, pageSize int) (ent.ListParams, error) {
	if page < 0 || pageSize < 0 || pageSize > analysisToolMaxPageSize {
		return ent.ListParams{}, analysisPageErr
	}
	if page == 0 {
		page = 1
	}
	if pageSize == 0 {
		pageSize = analysisToolDefaultPageSize
	}
	maxInt := int(^uint(0) >> 1)
	if page > maxInt/pageSize {
		return ent.ListParams{}, fmt.Errorf("%w: page is too large", errs.ErrInvalidInput)
	}
	return ent.ListParams{Page: page, PageSize: pageSize}, nil
}

func limitedAnalysisDescription(value string) string {
	cleaned := strings.TrimSpace(value)
	if len([]rune(cleaned)) <= analysisToolDescriptionLimit {
		return cleaned
	}
	return string([]rune(cleaned)[:analysisToolDescriptionLimit]) + "…"
}

func limitedAnalysisResultText(content, suffix string) string {
	full := content + suffix
	if len([]rune(full)) <= analysisToolTextLimit {
		return full
	}
	contentRunes := []rune(content)
	contentMax := max(analysisToolTextLimit-len([]rune(suffix))-len([]rune(analysisToolTruncationMarker)), 0)
	contentLimit := min(contentMax, len(contentRunes))
	return string(contentRunes[:contentLimit]) + analysisToolTruncationMarker + suffix
}
