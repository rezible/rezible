package evals

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	at "github.com/rezible/rezible/ent/agentturn"
	inv "github.com/rezible/rezible/ent/investigation"
	ifind "github.com/rezible/rezible/ent/investigationfinding"
	ifv "github.com/rezible/rezible/ent/investigationfindingversion"
	ihyp "github.com/rezible/rezible/ent/investigationhypothesis"
	ihv "github.com/rezible/rezible/ent/investigationhypothesisversion"
	ior "github.com/rezible/rezible/ent/investigationoutputreference"
	irep "github.com/rezible/rezible/ent/investigationreport"
	ke "github.com/rezible/rezible/ent/knowledgeentity"
	kev "github.com/rezible/rezible/ent/knowledgeevidence"
	knr "github.com/rezible/rezible/ent/knowledgerelationship"
	ksa "github.com/rezible/rezible/ent/knowledgesubjectalias"
	provread "github.com/rezible/rezible/ent/providerread"
	sae "github.com/rezible/rezible/ent/systemanalysisentry"
)

// investigationHarness evaluates the investigation agent. Its session starts when a situation's investigation
// starts: on raising it, or on a candidate without raising it.
type investigationHarness struct {
	agentHarnessBase
	observations   rez.SituationObservationService
	situations     rez.SituationService
	investigations rez.InvestigationService
}

func newInvestigationHarness(deps *agentHarnessDeps) *investigationHarness {
	return &investigationHarness{
		db:             deps.db,
		observations:   deps.observations,
		situations:     deps.situations,
		investigations: deps.investigations,
	}
}

func (h *investigationHarness) CheckKinds() []string {
	return investigationCheckKinds
}

// investigationSetup is the situation the investigation starts on: a title and the setup events whose
// observations it holds. A candidate stays unraised, with its investigation started as before raising a
// critical candidate; otherwise the situation is raised.
type investigationSetup struct {
	Situation struct {
		Title        string   `json:"title"`
		Observations []string `json:"observations"`
		Candidate    bool     `json:"candidate,omitempty"`
	} `json:"situation"`
}

func (h *investigationHarness) decodeSetup(raw json.RawMessage, setupEventRefs mapset.Set[string]) (*investigationSetup, error) {
	var setup investigationSetup
	if decodeErr := decodeStrict(raw, &setup); decodeErr != nil {
		return nil, fmt.Errorf("decode: %w", decodeErr)
	}
	if strings.TrimSpace(setup.Situation.Title) == "" {
		return nil, fmt.Errorf("the situation has no title")
	}
	if len(setup.Situation.Observations) == 0 {
		return nil, fmt.Errorf("the situation has no observations")
	}
	for _, ref := range setup.Situation.Observations {
		if !setupEventRefs.Contains(ref) {
			return nil, fmt.Errorf("the situation names %q, which is not a setup event", ref)
		}
	}
	return &setup, nil
}

func (h *investigationHarness) ValidateSetup(raw json.RawMessage, setupEventRefs mapset.Set[string]) error {
	_, decodeErr := h.decodeSetup(raw, setupEventRefs)
	return decodeErr
}

// Setup creates the situation with an investigation, and returns the investigation's session.
func (h *investigationHarness) Setup(ctx context.Context, raw json.RawMessage, observations map[string][]rez.SituationObservationRef) (uuid.UUID, error) {
	refs := mapset.NewSet[string]()
	for ref := range observations {
		refs.Add(ref)
	}
	setup, decodeErr := h.decodeSetup(raw, refs)
	if decodeErr != nil {
		return uuid.Nil, decodeErr
	}
	var situationObservations []rez.SituationObservationRef
	for _, ref := range setup.Situation.Observations {
		if len(observations[ref]) == 0 {
			return uuid.Nil, fmt.Errorf("event %s produced no observation", ref)
		}
		situationObservations = append(situationObservations, observations[ref]...)
	}
	params := rez.CreateSituationParams{
		Title:        setup.Situation.Title,
		Observations: situationObservations,
	}
	situation, createErr := h.situations.CreateSituation(ctx, params)
	if createErr != nil {
		return uuid.Nil, fmt.Errorf("create the situation: %w", createErr)
	}
	if scopesErr := h.storeScopes(ctx, situationObservations); scopesErr != nil {
		return uuid.Nil, scopesErr
	}
	if setup.Situation.Candidate {
		started, startErr := h.situations.StartSituationInvestigation(ctx, situation.ID)
		if startErr != nil {
			return uuid.Nil, fmt.Errorf("start the candidate's investigation: %w", startErr)
		}
		situation = started
	} else {
		raiseParams := rez.RaiseSituationParams{StartInvestigation: true, Reason: scenarioRaiseReason}
		raised, raiseErr := h.situations.RaiseSituation(ctx, situation.ID, raiseParams)
		if raiseErr != nil {
			return uuid.Nil, fmt.Errorf("raise the situation: %w", raiseErr)
		}
		situation = raised
	}
	if situation.InvestigationID == nil {
		return uuid.Nil, fmt.Errorf("the situation has no investigation")
	}
	investigation, queryErr := h.db.Client(ctx).Investigation.Get(ctx, *situation.InvestigationID)
	if queryErr != nil {
		return uuid.Nil, fmt.Errorf("find the situation's investigation: %w", queryErr)
	}
	return investigation.AgentSessionID, nil
}

// storeScopes has the situation's setup observations processed as detection processes them, and waits until
// each has a stored scope, so later events correlate with the situation. Processing an
// observation a situation has refreshes that situation and places nothing.
func (h *investigationHarness) storeScopes(ctx context.Context, refs []rez.SituationObservationRef) error {
	unique := mapset.NewSet[rez.SituationObservationRef]()
	for _, ref := range refs {
		if notifyErr := h.observations.NotifyObservationChanged(ctx, ref); notifyErr != nil {
			return fmt.Errorf("process setup observation: %w", notifyErr)
		}
		unique.Add(ref)
	}
	return waitUntil(ctx, func() (string, error) {
		stored, loadErr := h.situations.LoadObservationScopes(ctx, unique.ToSlice())
		if loadErr != nil {
			return "", fmt.Errorf("load setup observation scopes: %w", loadErr)
		}
		if len(stored) < unique.Cardinality() {
			return fmt.Sprintf("%d of %d setup observation scopes", len(stored), unique.Cardinality()), nil
		}
		return "", nil
	})
}

func (h *investigationHarness) investigation(ctx context.Context, sessionID uuid.UUID) (*ent.Investigation, error) {
	queryInvestigation := h.db.Client(ctx).Investigation.Query().
		Where(inv.AgentSessionID(sessionID))
	investigation, queryErr := queryInvestigation.Only(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("find the session's investigation: %w", queryErr)
	}
	return investigation, nil
}

// scenarioRaiseReason is the reason recorded when a scenario raises its situation.
const scenarioRaiseReason = "Raised by an evaluation scenario"

func (h *investigationHarness) Raise(ctx context.Context, sessionID uuid.UUID) error {
	investigation, findErr := h.investigation(ctx, sessionID)
	if findErr != nil {
		return findErr
	}
	situation, situationErr := investigation.QuerySituations().Only(ctx)
	if situationErr != nil {
		return fmt.Errorf("find the investigation's situation: %w", situationErr)
	}
	params := rez.RaiseSituationParams{StartInvestigation: true, Reason: scenarioRaiseReason}
	if _, raiseErr := h.situations.RaiseSituation(ctx, situation.ID, params); raiseErr != nil {
		return fmt.Errorf("raise the situation: %w", raiseErr)
	}
	return nil
}

// WaitForEvidence waits until the investigation's analysis has an entry for each event.
func (h *investigationHarness) WaitForEvidence(ctx context.Context, sessionID uuid.UUID, eventIDs []uuid.UUID) error {
	investigation, findErr := h.investigation(ctx, sessionID)
	if findErr != nil {
		return findErr
	}
	references := make([]string, len(eventIDs))
	for i, eventID := range eventIDs {
		references[i] = "normalized_event:" + eventID.String()
	}
	return waitUntil(ctx, func() (string, error) {
		queryEntries := h.db.Client(ctx).SystemAnalysisEntry.Query().
			Where(sae.AnalysisID(investigation.SystemAnalysisID), sae.ReferenceIn(references...))
		entries, countErr := queryEntries.Count(ctx)
		if countErr != nil {
			return "", fmt.Errorf("count analysis entries: %w", countErr)
		}
		if entries < len(references) {
			return fmt.Sprintf("%d of %d events in the investigation's analysis", entries, len(references)), nil
		}
		return "", nil
	})
}

func (h *investigationHarness) Ask(ctx context.Context, sessionID uuid.UUID, text, key string) error {
	investigation, findErr := h.investigation(ctx, sessionID)
	if findErr != nil {
		return findErr
	}
	params := rez.SubmitInvestigationUserInputParams{InvestigationID: investigation.ID, Text: text, SubmissionKey: key}
	if _, submitErr := h.investigations.SubmitInvestigationUserInput(ctx, params); submitErr != nil {
		return fmt.Errorf("submit the question: %w", submitErr)
	}
	return nil
}

func (h *investigationHarness) Outputs(records Records) any {
	return records.Investigation.Outputs()
}

// Records reads the investigation's published outputs, what each cites, and the session's provider reads.
func (h *investigationHarness) Records(ctx context.Context, sessionID uuid.UUID) (Records, error) {
	var records Records
	investigation, findErr := h.investigation(ctx, sessionID)
	if findErr != nil {
		return records, findErr
	}
	client := h.db.Client(ctx)

	queryReports := client.InvestigationReport.Query().
		Where(irep.InvestigationID(investigation.ID)).
		Order(ent.Asc(irep.FieldCreatedAt))
	reports, reportsErr := queryReports.All(ctx)
	if reportsErr != nil {
		return records, fmt.Errorf("query reports: %w", reportsErr)
	}
	// Versions newest first, so each output's first version is its latest.
	queryFindings := client.InvestigationFinding.Query().
		Where(ifind.InvestigationID(investigation.ID)).
		WithVersions(func(query *ent.InvestigationFindingVersionQuery) {
			query.Order(ent.Desc(ifv.FieldCreatedAt), ent.Desc(ifv.FieldID))
		})
	findings, findingsErr := queryFindings.All(ctx)
	if findingsErr != nil {
		return records, fmt.Errorf("query findings: %w", findingsErr)
	}
	queryHypotheses := client.InvestigationHypothesis.Query().
		Where(ihyp.InvestigationID(investigation.ID)).
		WithVersions(func(query *ent.InvestigationHypothesisVersionQuery) {
			query.Order(ent.Desc(ihv.FieldCreatedAt), ent.Desc(ihv.FieldID))
		})
	hypotheses, hypothesesErr := queryHypotheses.All(ctx)
	if hypothesesErr != nil {
		return records, fmt.Errorf("query hypotheses: %w", hypothesesErr)
	}
	reads, readsErr := h.loadReads(ctx, provread.AgentSessionID(sessionID))
	if readsErr != nil {
		return records, readsErr
	}
	for _, read := range reads {
		records.Reads = append(records.Reads, read)
	}

	reportIDs := make([]uuid.UUID, 0, len(reports))
	for _, report := range reports {
		reportIDs = append(reportIDs, report.ID)
	}
	// Every version's references load, so the result shows what each version cited.
	var findingVersionIDs, hypothesisVersionIDs []uuid.UUID
	for _, finding := range findings {
		for _, version := range finding.Edges.Versions {
			findingVersionIDs = append(findingVersionIDs, version.ID)
		}
	}
	for _, hypothesis := range hypotheses {
		for _, version := range hypothesis.Edges.Versions {
			hypothesisVersionIDs = append(hypothesisVersionIDs, version.ID)
		}
	}
	queryReferences := client.InvestigationOutputReference.Query().
		Where(ior.Or(
			ior.ReportIDIn(reportIDs...),
			ior.FindingVersionIDIn(findingVersionIDs...),
			ior.HypothesisVersionIDIn(hypothesisVersionIDs...),
		))
	references, referencesErr := queryReferences.All(ctx)
	if referencesErr != nil {
		return records, fmt.Errorf("query output references: %w", referencesErr)
	}
	var evidenceIDs, otherReadIDs []uuid.UUID
	for _, reference := range references {
		if reference.KnowledgeEvidenceID != nil {
			evidenceIDs = append(evidenceIDs, *reference.KnowledgeEvidenceID)
		}
		if readID := reference.ProviderReadID; readID != nil {
			if _, known := reads[*readID]; !known {
				otherReadIDs = append(otherReadIDs, *readID)
			}
		}
	}
	// A cited read the session did not make, such as a scheduled read, is cited but not one of its reads.
	citableReads := maps.Clone(reads)
	if len(otherReadIDs) > 0 {
		otherReads, otherReadsErr := h.loadReads(ctx, provread.IDIn(otherReadIDs...))
		if otherReadsErr != nil {
			return records, otherReadsErr
		}
		maps.Copy(citableReads, otherReads)
	}
	evidence, evidenceErr := h.loadCitedEvidence(ctx, evidenceIDs)
	if evidenceErr != nil {
		return records, evidenceErr
	}
	// cited returns what the output with the given ID cites.
	cited := func(outputID uuid.UUID) ([]CitedEvidence, []RecordedRead) {
		var citedEvidence []CitedEvidence
		var citedReads []RecordedRead
		for _, reference := range references {
			isOutput := (reference.ReportID != nil && *reference.ReportID == outputID) ||
				(reference.FindingVersionID != nil && *reference.FindingVersionID == outputID) ||
				(reference.HypothesisVersionID != nil && *reference.HypothesisVersionID == outputID)
			if !isOutput {
				continue
			}
			if reference.KnowledgeEvidenceID != nil {
				citedEvidence = append(citedEvidence, evidence[*reference.KnowledgeEvidenceID])
			}
			if reference.ProviderReadID != nil {
				if read, known := citableReads[*reference.ProviderReadID]; known {
					citedReads = append(citedReads, read)
				}
			}
		}
		return citedEvidence, citedReads
	}

	turnSequences, sequencesErr := h.turnSequences(ctx, sessionID)
	if sequencesErr != nil {
		return records, sequencesErr
	}
	outputs := &records.Investigation
	outputs.Citations = []OutputCitations{}
	addCitations := func(name string, outputID, turnID uuid.UUID) {
		citedEvidence, citedReads := cited(outputID)
		outputs.Citations = append(outputs.Citations, OutputCitations{
			Output:       name,
			TurnSequence: turnSequences[turnID],
			Evidence:     append([]CitedEvidence{}, citedEvidence...),
			Reads:        append([]RecordedRead{}, citedReads...),
		})
	}
	for index, report := range reports {
		addCitations(fmt.Sprintf("report %d", index+1), report.ID, report.AgentTurnID)
	}
	for _, finding := range findings {
		kind := "finding"
		if finding.UserInputID != nil {
			kind = "answer"
		}
		for _, version := range slices.Backward(finding.Edges.Versions) {
			addCitations(kind+": "+version.Title, version.ID, version.AgentTurnID)
		}
	}
	for _, hypothesis := range hypotheses {
		for _, version := range slices.Backward(hypothesis.Edges.Versions) {
			addCitations("hypothesis: "+version.Title, version.ID, version.AgentTurnID)
		}
	}
	for _, report := range reports {
		citedEvidence, citedReads := cited(report.ID)
		output := RecordedOutput{TurnID: report.AgentTurnID, Text: report.Text, Evidence: citedEvidence, Reads: citedReads}
		for _, next := range report.NextChecks {
			output.NextChecks = append(output.NextChecks, next.Check+" — "+next.Reason)
		}
		outputs.Reports = append(outputs.Reports, output)
	}
	for _, finding := range findings {
		if len(finding.Edges.Versions) == 0 {
			continue
		}
		latest := finding.Edges.Versions[0]
		citedEvidence, citedReads := cited(latest.ID)
		output := RecordedOutput{TurnID: latest.AgentTurnID, Title: latest.Title, Text: latest.Body, Evidence: citedEvidence, Reads: citedReads}
		// An answer is a finding written for a person's question.
		if finding.UserInputID != nil {
			outputs.Answers = append(outputs.Answers, output)
		} else {
			outputs.Findings = append(outputs.Findings, output)
		}
	}
	for _, hypothesis := range hypotheses {
		if len(hypothesis.Edges.Versions) == 0 {
			continue
		}
		latest := hypothesis.Edges.Versions[0]
		citedEvidence, citedReads := cited(latest.ID)
		output := RecordedOutput{TurnID: latest.AgentTurnID, Title: latest.Title, Text: latest.Justification, Evidence: citedEvidence, Reads: citedReads}
		outputs.Hypotheses = append(outputs.Hypotheses, output)
	}

	queryLatestTurn := client.AgentTurn.Query().
		Where(at.AgentSessionID(sessionID), at.StatusEQ(at.StatusCompleted)).
		Order(ent.Desc(at.FieldSequence))
	latestTurn, latestErr := queryLatestTurn.First(ctx)
	if latestErr != nil {
		if !ent.IsNotFound(latestErr) {
			return records, fmt.Errorf("query latest completed turn: %w", latestErr)
		}
	}
	if latestTurn != nil {
		outputs.LatestCompletedTurnID = latestTurn.ID
	}
	situation, situationErr := investigation.QuerySituations().Only(ctx)
	if situationErr != nil {
		return records, fmt.Errorf("query the investigation's situation: %w", situationErr)
	}
	outputs.Candidate = situation.RaisedAt == nil && situation.ClosedAt == nil
	turns, tokens, turnsErr := h.countTurns(ctx, sessionID)
	if turnsErr != nil {
		return records, turnsErr
	}
	records.Turns = turns
	records.Tokens = tokens
	return records, nil
}

// turnSequences are the sequences of the session's turns, by turn ID.
func (h *investigationHarness) turnSequences(ctx context.Context, sessionID uuid.UUID) (map[uuid.UUID]int, error) {
	turns, queryErr := h.db.Client(ctx).AgentTurn.Query().
		Where(at.AgentSessionID(sessionID)).
		All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("query turns: %w", queryErr)
	}
	sequences := make(map[uuid.UUID]int, len(turns))
	for _, turn := range turns {
		sequences[turn.ID] = turn.Sequence
	}
	return sequences, nil
}

// loadCitedEvidence resolves each piece of evidence to the entities it is about: its subject entity, or both
// ends of its subject relationship.
func (h *investigationHarness) loadCitedEvidence(ctx context.Context, evidenceIDs []uuid.UUID) (map[uuid.UUID]CitedEvidence, error) {
	cited := make(map[uuid.UUID]CitedEvidence, len(evidenceIDs))
	if len(evidenceIDs) == 0 {
		return cited, nil
	}
	client := h.db.Client(ctx)
	queryEvidence := client.KnowledgeEvidence.Query().
		Where(kev.IDIn(evidenceIDs...)).
		WithEvent()
	evidence, evidenceErr := queryEvidence.All(ctx)
	if evidenceErr != nil {
		return nil, fmt.Errorf("query cited evidence: %w", evidenceErr)
	}
	aliasIDs := make([]uuid.UUID, 0, len(evidence))
	for _, item := range evidence {
		aliasIDs = append(aliasIDs, item.SubjectAliasID)
	}
	queryAliases := client.KnowledgeSubjectAlias.Query().
		Where(ksa.IDIn(aliasIDs...))
	aliases, aliasesErr := queryAliases.All(ctx)
	if aliasesErr != nil {
		return nil, fmt.Errorf("query evidence subjects: %w", aliasesErr)
	}
	var relationshipIDs []uuid.UUID
	entityIDs := mapset.NewSet[uuid.UUID]()
	for _, alias := range aliases {
		if alias.EntityID != nil {
			entityIDs.Add(*alias.EntityID)
		}
		if alias.RelationshipID != nil {
			relationshipIDs = append(relationshipIDs, *alias.RelationshipID)
		}
	}
	queryRelationships := client.KnowledgeRelationship.Query().
		Where(knr.IDIn(relationshipIDs...))
	relationships, relationshipsErr := queryRelationships.All(ctx)
	if relationshipsErr != nil {
		return nil, fmt.Errorf("query evidence relationships: %w", relationshipsErr)
	}
	relationshipEnds := make(map[uuid.UUID][]uuid.UUID, len(relationships))
	for _, relationship := range relationships {
		ends := []uuid.UUID{relationship.SourceEntityID, relationship.TargetEntityID}
		relationshipEnds[relationship.ID] = ends
		entityIDs.Append(ends...)
	}
	queryEntities := client.KnowledgeEntity.Query().
		Where(ke.IDIn(entityIDs.ToSlice()...))
	entities, entitiesErr := queryEntities.All(ctx)
	if entitiesErr != nil {
		return nil, fmt.Errorf("query evidence entities: %w", entitiesErr)
	}
	recordedEntities := make(map[uuid.UUID]RecordedEntity, len(entities))
	for _, entity := range entities {
		recordedEntities[entity.ID] = RecordedEntity{Kind: entity.Kind, Name: entity.State.DisplayName}
	}
	subjects := make(map[uuid.UUID][]uuid.UUID, len(aliases))
	for _, alias := range aliases {
		switch {
		case alias.EntityID != nil:
			subjects[alias.ID] = []uuid.UUID{*alias.EntityID}
		case alias.RelationshipID != nil:
			subjects[alias.ID] = relationshipEnds[*alias.RelationshipID]
		}
	}
	for _, item := range evidence {
		var about []RecordedEntity
		for _, entityID := range subjects[item.SubjectAliasID] {
			if entity, known := recordedEntities[entityID]; known {
				about = append(about, entity)
			}
		}
		var attributes map[string]any
		if decodeErr := json.Unmarshal(item.Edges.Event.Attributes, &attributes); decodeErr != nil {
			return nil, fmt.Errorf("decode cited event attributes: %w", decodeErr)
		}
		cited[item.ID] = CitedEvidence{Ref: item.ID.String(), Entities: about, EventKind: item.Edges.Event.Kind, Attributes: attributes}
	}
	return cited, nil
}
