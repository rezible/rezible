package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/predicate"
	"github.com/rezible/rezible/ent/schema/schematypes"
	rezai "github.com/rezible/rezible/pkg/ai"
	"github.com/rezible/rezible/pkg/errs"

	apr "github.com/rezible/rezible/ent/agentproviderread"
	at "github.com/rezible/rezible/ent/agentturn"
	invf "github.com/rezible/rezible/ent/investigationfinding"
	invfv "github.com/rezible/rezible/ent/investigationfindingversion"
	invfvl "github.com/rezible/rezible/ent/investigationfindingversionlink"
	invh "github.com/rezible/rezible/ent/investigationhypothesis"
	invhv "github.com/rezible/rezible/ent/investigationhypothesisversion"
	invor "github.com/rezible/rezible/ent/investigationoutputreference"
	invr "github.com/rezible/rezible/ent/investigationreport"
	invui "github.com/rezible/rezible/ent/investigationuserinput"
	ke "github.com/rezible/rezible/ent/knowledgeevidence"
)

const investigationAnswerKeyPrefix = "answer:"

const maxInvestigationReportSummaryLength = 400

func (s *InvestigationService) PublishInvestigationReport(ctx context.Context, scope rez.InvestigationPublicationScope, params rez.PublishInvestigationReportParams) (*ent.InvestigationReport, error) {
	invId := scope.InvestigationID
	text := strings.TrimSpace(params.Text)
	if invId == uuid.Nil || scope.AgentTurnID == uuid.Nil || text == "" {
		return nil, fmt.Errorf("%w: investigation, turn and report text are required", errs.ErrInvalidInput)
	}
	summary := strings.TrimSpace(params.Summary)
	if utf8.RuneCountInString(summary) > maxInvestigationReportSummaryLength {
		return nil, fmt.Errorf("%w: report summary must be at most %d characters", errs.ErrInvalidInput, maxInvestigationReportSummaryLength)
	}
	evidenceIDs := s.normalizeInvestigationEvidenceIDs(params.EvidenceIDs)
	nextChecks, nextChecksErr := s.normalizeInvestigationNextChecks(params.NextChecks)
	if nextChecksErr != nil {
		return nil, nextChecksErr
	}

	fp := &investigationOutputFingerprintPayload{
		OutputType: "report",
		Identity:   invId.String(),
		Payload: investigationReportFingerprintPayload{
			Text:        text,
			Summary:     summary,
			EvidenceIDs: evidenceIDs,
			NextChecks:  nextChecks,
		},
	}
	fingerprint, fingerprintErr := fp.Fingerprint()
	if fingerprintErr != nil {
		return nil, fmt.Errorf("fingerprint investigation report: %w", fingerprintErr)
	}

	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.InvestigationReport, error) {
		current, turn, prepareErr := s.prepareInvestigationOutputWrite(ctx, invId, scope.AgentTurnID)
		if prepareErr != nil {
			return nil, prepareErr
		}

		queryExisting := tx.InvestigationReport.Query().
			Where(
				invr.InvestigationID(current.ID),
				invr.AgentTurnID(turn.ID),
				invr.Fingerprint(fingerprint),
			)
		existingID, queryErr := queryExisting.OnlyID(ctx)
		if queryErr == nil {
			return s.getInvestigationReport(ctx, existingID)
		}
		if !ent.IsNotFound(queryErr) {
			return nil, fmt.Errorf("find repeated investigation report: %w", queryErr)
		}

		createReport := tx.InvestigationReport.Create().
			SetInvestigationID(current.ID).
			SetAgentTurnID(turn.ID).
			SetText(text).
			SetSummary(summary).
			SetNextChecks(nextChecks).
			SetFingerprint(fingerprint)
		created, saveErr := createReport.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save investigation report publication: %w", saveErr)
		}

		reportRef := investigationOutputRef{
			analysisID:     current.SystemAnalysisID,
			agentSessionID: current.AgentSessionID,
			reportID:       &created.ID,
		}
		if referenceErr := s.saveInvestigationEvidenceIDs(ctx, reportRef, evidenceIDs, params.CitedItems); referenceErr != nil {
			return nil, referenceErr
		}
		return s.getInvestigationReport(ctx, created.ID)
	})
}

// normalizeInvestigationNextChecks trims each next check and rejects more than rezai.MaxNextChecks, an empty
// check or an over-long one.
func (s *InvestigationService) normalizeInvestigationNextChecks(checks []schematypes.InvestigationNextCheck) ([]schematypes.InvestigationNextCheck, error) {
	if len(checks) > rezai.MaxNextChecks {
		return nil, fmt.Errorf("%w: a report has at most %d next checks", errs.ErrInvalidInput, rezai.MaxNextChecks)
	}
	normalized := make([]schematypes.InvestigationNextCheck, len(checks))
	for index, check := range checks {
		next := schematypes.InvestigationNextCheck{
			Check:  strings.TrimSpace(check.Check),
			Reason: strings.TrimSpace(check.Reason),
		}
		if next.Check == "" || next.Reason == "" {
			return nil, fmt.Errorf("%w: next check %d needs a check and a reason", errs.ErrInvalidInput, index+1)
		}
		if utf8.RuneCountInString(next.Check) > rezai.MaxNextCheckLength {
			return nil, fmt.Errorf("%w: next check %d is longer than %d characters", errs.ErrInvalidInput, index+1, rezai.MaxNextCheckLength)
		}
		if utf8.RuneCountInString(next.Reason) > rezai.MaxNextCheckReasonLength {
			return nil, fmt.Errorf("%w: next check %d's reason is longer than %d characters", errs.ErrInvalidInput, index+1, rezai.MaxNextCheckReasonLength)
		}
		normalized[index] = next
	}
	return normalized, nil
}

func (s *InvestigationService) makeFindingVersionPreds(turnId uuid.UUID, fingerprint string, findingPred predicate.InvestigationFinding) []predicate.InvestigationFindingVersion {
	return []predicate.InvestigationFindingVersion{
		invfv.AgentTurnID(turnId),
		invfv.Fingerprint(fingerprint),
		invfv.HasFindingWith(findingPred),
	}
}

func (s *InvestigationService) PublishInvestigationFinding(ctx context.Context, scope rez.InvestigationPublicationScope, input rez.PublishInvestigationFindingParams) (*ent.InvestigationFindingVersion, error) {
	investigationID, turnID := scope.InvestigationID, scope.AgentTurnID
	params := rez.PublishInvestigationFindingParams{
		Key:               strings.TrimSpace(input.Key),
		Title:             strings.TrimSpace(input.Title),
		Body:              strings.TrimSpace(input.Body),
		EvidenceIDs:       s.normalizeInvestigationEvidenceIDs(input.EvidenceIDs),
		CitedItems:        input.CitedItems,
		FindingReferences: s.normalizeFindingVersionReferences(input.FindingReferences),
	}
	if investigationID == uuid.Nil || turnID == uuid.Nil || params.Key == "" || params.Title == "" || params.Body == "" {
		return nil, fmt.Errorf("%w: investigation, turn, key, title and body are required", errs.ErrInvalidInput)
	}
	if strings.HasPrefix(params.Key, investigationAnswerKeyPrefix) {
		return nil, fmt.Errorf("%w: finding keys beginning with %q are reserved", errs.ErrInvalidInput, investigationAnswerKeyPrefix)
	}

	fp := &investigationOutputFingerprintPayload{
		OutputType: "finding",
		Identity:   params.Key,
		Payload: investigationFindingFingerprintPayload{
			Key:               params.Key,
			Title:             params.Title,
			Body:              params.Body,
			EvidenceIDs:       params.EvidenceIDs,
			FindingReferences: s.fingerprintFindingReferences(params.FindingReferences),
		},
	}
	fingerprint, fingerprintErr := fp.Fingerprint()
	if fingerprintErr != nil {
		return nil, fmt.Errorf("fingerprint investigation finding: %w", fingerprintErr)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.InvestigationFindingVersion, error) {
		current, turn, prepareErr := s.prepareInvestigationOutputWrite(ctx, investigationID, turnID)
		if prepareErr != nil {
			return nil, prepareErr
		}

		queryExisting := tx.InvestigationFindingVersion.Query().
			Where(s.makeFindingVersionPreds(turn.ID, fingerprint, invf.InvestigationID(current.ID))...)
		existingID, queryErr := queryExisting.OnlyID(ctx)
		if queryErr == nil {
			return s.getFindingVersion(ctx, current.ID, existingID)
		}
		if !ent.IsNotFound(queryErr) {
			return nil, fmt.Errorf("find repeated investigation finding: %w", queryErr)
		}
		stable, stableErr := s.findOrCreateInvestigationFinding(ctx, current.ID, params.Key, nil)
		if stableErr != nil {
			return nil, stableErr
		}

		createVersion := tx.InvestigationFindingVersion.Create().
			SetFindingID(stable.ID).
			SetAgentTurnID(turn.ID).
			SetTitle(params.Title).
			SetBody(params.Body).
			SetFingerprint(fingerprint)
		created, saveErr := createVersion.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save investigation finding version: %w", saveErr)
		}

		findingRef := investigationOutputRef{
			analysisID:       current.SystemAnalysisID,
			agentSessionID:   current.AgentSessionID,
			findingVersionID: &created.ID,
		}
		if refErr := s.saveInvestigationEvidenceIDs(ctx, findingRef, params.EvidenceIDs, params.CitedItems); refErr != nil {
			return nil, refErr
		}
		if linkErr := s.saveFindingVersionReferences(ctx, created.ID, params.FindingReferences); linkErr != nil {
			return nil, linkErr
		}
		return s.getFindingVersion(ctx, current.ID, created.ID)
	})
}

func (s *InvestigationService) PublishInvestigationAnswer(ctx context.Context, scope rez.InvestigationPublicationScope, input rez.PublishInvestigationAnswerParams) (*ent.InvestigationFindingVersion, error) {
	investigationID, turnID := scope.InvestigationID, scope.AgentTurnID
	params := rez.PublishInvestigationAnswerParams{
		Title:             strings.TrimSpace(input.Title),
		Body:              strings.TrimSpace(input.Body),
		EvidenceIDs:       s.normalizeInvestigationEvidenceIDs(input.EvidenceIDs),
		CitedItems:        input.CitedItems,
		FindingReferences: s.normalizeFindingVersionReferences(input.FindingReferences),
	}
	if investigationID == uuid.Nil || turnID == uuid.Nil || params.Title == "" || params.Body == "" {
		return nil, fmt.Errorf("%w: investigation, turn, title and body are required", errs.ErrInvalidInput)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.InvestigationFindingVersion, error) {
		current, turn, prepareErr := s.prepareInvestigationOutputWrite(ctx, investigationID, turnID)
		if prepareErr != nil {
			return nil, prepareErr
		}
		assignedQuery := tx.InvestigationUserInput.Query().
			Where(invui.InvestigationID(current.ID), invui.AgentTurnID(turn.ID))
		userInput, assignedErr := assignedQuery.Only(ctx)
		if ent.IsNotFound(assignedErr) {
			return nil, fmt.Errorf("%w: this turn has no assigned user question", errs.ErrInvalidInput)
		}
		if assignedErr != nil {
			return nil, fmt.Errorf("load assigned investigation question: %w", assignedErr)
		}

		fp := &investigationOutputFingerprintPayload{
			OutputType: "answer",
			Identity:   userInput.ID.String(),
			Payload: investigationAnswerFingerprintPayload{
				Title:             params.Title,
				Body:              params.Body,
				EvidenceIDs:       params.EvidenceIDs,
				FindingReferences: s.fingerprintFindingReferences(params.FindingReferences),
			},
		}
		fingerprint, fingerprintErr := fp.Fingerprint()
		if fingerprintErr != nil {
			return nil, fmt.Errorf("fingerprint investigation answer: %w", fingerprintErr)
		}

		key := investigationAnswerKeyPrefix + userInput.ID.String()
		findingPred := invf.And(
			invf.InvestigationID(current.ID),
			invf.UserInputID(userInput.ID),
			invf.Key(key),
		)
		queryExisting := tx.InvestigationFindingVersion.Query().
			Where(s.makeFindingVersionPreds(turn.ID, fingerprint, findingPred)...)
		existingID, queryErr := queryExisting.OnlyID(ctx)
		if queryErr == nil {
			return s.getFindingVersion(ctx, current.ID, existingID)
		}
		if !ent.IsNotFound(queryErr) {
			return nil, fmt.Errorf("find repeated investigation answer: %w", queryErr)
		}
		inputID := userInput.ID
		stable, stableErr := s.findOrCreateInvestigationFinding(ctx, current.ID, key, &inputID)
		if stableErr != nil {
			return nil, stableErr
		}

		createVersion := tx.InvestigationFindingVersion.Create().
			SetFindingID(stable.ID).
			SetAgentTurnID(turn.ID).
			SetTitle(params.Title).
			SetBody(params.Body).
			SetFingerprint(fingerprint)
		created, saveErr := createVersion.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save investigation answer version: %w", saveErr)
		}

		findingRef := investigationOutputRef{
			analysisID:       current.SystemAnalysisID,
			agentSessionID:   current.AgentSessionID,
			findingVersionID: &created.ID,
		}
		if referenceErr := s.saveInvestigationEvidenceIDs(ctx, findingRef, params.EvidenceIDs, params.CitedItems); referenceErr != nil {
			return nil, referenceErr
		}
		if linkErr := s.saveFindingVersionReferences(ctx, created.ID, params.FindingReferences); linkErr != nil {
			return nil, linkErr
		}
		return s.getFindingVersion(ctx, current.ID, created.ID)
	})
}

func (s *InvestigationService) PublishInvestigationHypothesis(ctx context.Context, scope rez.InvestigationPublicationScope, params rez.PublishInvestigationHypothesisParams) (*ent.InvestigationHypothesisVersion, error) {
	investigationID, turnID := scope.InvestigationID, scope.AgentTurnID
	params.Key = strings.TrimSpace(params.Key)
	params.Title = strings.TrimSpace(params.Title)
	params.Justification = strings.TrimSpace(params.Justification)
	params.Status = invhv.Status(strings.TrimSpace(string(params.Status)))
	params.EvidenceIDs = s.normalizeInvestigationEvidenceIDs(params.EvidenceIDs)
	if investigationID == uuid.Nil || turnID == uuid.Nil || params.Key == "" || params.Title == "" || params.Justification == "" {
		return nil, fmt.Errorf("%w: investigation, turn, key, title and justification are required", errs.ErrInvalidInput)
	}
	switch params.Status {
	case invhv.StatusOpen, invhv.StatusSupported, invhv.StatusDisproven, invhv.StatusInconclusive:
	default:
		return nil, fmt.Errorf("%w: invalid hypothesis status %q", errs.ErrInvalidInput, params.Status)
	}

	fp := &investigationOutputFingerprintPayload{
		OutputType: "hypothesis",
		Identity:   params.Key,
		Payload: investigationHypothesisFingerprintPayload{
			Key:           params.Key,
			Title:         params.Title,
			Justification: params.Justification,
			Status:        params.Status,
			EvidenceIDs:   params.EvidenceIDs,
		},
	}
	fingerprint, fingerprintErr := fp.Fingerprint()
	if fingerprintErr != nil {
		return nil, fmt.Errorf("fingerprint investigation hypothesis: %w", fingerprintErr)
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.InvestigationHypothesisVersion, error) {
		current, turn, prepareErr := s.prepareInvestigationOutputWrite(ctx, investigationID, turnID)
		if prepareErr != nil {
			return nil, prepareErr
		}

		queryExisting := tx.InvestigationHypothesisVersion.Query().
			Where(
				invhv.AgentTurnID(turn.ID),
				invhv.Fingerprint(fingerprint),
				invhv.HasHypothesisWith(invh.InvestigationID(current.ID), invh.Key(params.Key)),
			)
		existingID, queryErr := queryExisting.OnlyID(ctx)
		if queryErr == nil {
			return s.getHypothesisVersion(ctx, current.ID, existingID)
		}
		if !ent.IsNotFound(queryErr) {
			return nil, fmt.Errorf("find repeated investigation hypothesis: %w", queryErr)
		}

		stable, stableErr := s.findOrCreateInvestigationHypothesis(ctx, current.ID, params.Key)
		if stableErr != nil {
			return nil, stableErr
		}

		createVersion := tx.InvestigationHypothesisVersion.Create().
			SetHypothesisID(stable.ID).
			SetAgentTurnID(turn.ID).
			SetTitle(params.Title).
			SetJustification(params.Justification).
			SetStatus(params.Status).
			SetFingerprint(fingerprint)
		created, saveErr := createVersion.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("save investigation hypothesis version: %w", saveErr)
		}

		hypRef := investigationOutputRef{
			analysisID:          current.SystemAnalysisID,
			agentSessionID:      current.AgentSessionID,
			hypothesisVersionID: &created.ID,
		}
		if refErr := s.saveInvestigationEvidenceIDs(ctx, hypRef, params.EvidenceIDs, params.CitedItems); refErr != nil {
			return nil, refErr
		}
		return s.getHypothesisVersion(ctx, current.ID, created.ID)
	})
}

// GetInvestigationReport returns the newest report eligible for the selection, or nil when none is. Latest
// takes a report from any turn that is not queued, including one that failed or was stopped after publishing
// it; completed takes only reports of completed turns. A missing investigation is not found.
func (s *InvestigationService) GetInvestigationReport(ctx context.Context, params rez.GetInvestigationReportParams) (*ent.InvestigationReport, error) {
	selection := params.Selection
	if selection == "" {
		selection = rez.InvestigationReportSelectionLatest
	}
	if selection != rez.InvestigationReportSelectionLatest && selection != rez.InvestigationReportSelectionCompleted {
		return nil, fmt.Errorf("%w: report selection must be latest or completed", errs.ErrInvalidInput)
	}

	queryReports := s.investigationReportsQuery(ctx).
		Where(invr.InvestigationID(params.InvestigationID))
	reports, queryErr := queryReports.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("list investigation report publications: %w", queryErr)
	}
	eligible := make([]*ent.InvestigationReport, 0, len(reports))
	for _, report := range reports {
		turn := report.Edges.AgentTurn
		if turn == nil || turn.Status == at.StatusQueued {
			continue
		}
		if selection == rez.InvestigationReportSelectionCompleted && turn.Status != at.StatusCompleted {
			continue
		}
		eligible = append(eligible, report)
	}
	sort.Slice(eligible, func(i, j int) bool {
		return s.outputPublicationNewer(eligible[i].Edges.AgentTurn, eligible[i].CreatedAt, eligible[i].ID, eligible[j].Edges.AgentTurn, eligible[j].CreatedAt, eligible[j].ID)
	})
	if len(eligible) == 0 {
		// No report is an answer only for an investigation the caller can read.
		if _, parentErr := s.db.Client(ctx).Investigation.Get(ctx, params.InvestigationID); parentErr != nil {
			return nil, fmt.Errorf("get investigation for report: %w", parentErr)
		}
		return nil, nil
	}
	return eligible[0], nil
}

func (s *InvestigationService) GetInvestigationFindingVersion(ctx context.Context, investigationID, versionID uuid.UUID) (*ent.InvestigationFindingVersion, error) {
	if investigationID == uuid.Nil || versionID == uuid.Nil {
		return nil, fmt.Errorf("%w: investigation and version IDs are required", errs.ErrInvalidInput)
	}
	return s.getFindingVersion(ctx, investigationID, versionID)
}

func (s *InvestigationService) GetInvestigationHypothesisVersion(ctx context.Context, investigationID, versionID uuid.UUID) (*ent.InvestigationHypothesisVersion, error) {
	if investigationID == uuid.Nil || versionID == uuid.Nil {
		return nil, fmt.Errorf("%w: investigation and version IDs are required", errs.ErrInvalidInput)
	}
	return s.getHypothesisVersion(ctx, investigationID, versionID)
}

func (s *InvestigationService) GetInvestigationOutputVersion(ctx context.Context, investigationID, versionID uuid.UUID) (*rez.InvestigationOutputVersion, error) {
	if investigationID == uuid.Nil || versionID == uuid.Nil {
		return nil, fmt.Errorf("%w: investigation and version IDs are required", errs.ErrInvalidInput)
	}
	lookupReport := s.db.Client(ctx).InvestigationReport.Query().
		Where(invr.ID(versionID), invr.InvestigationID(investigationID))
	isReport, reportErr := lookupReport.Exist(ctx)
	if reportErr != nil {
		return nil, fmt.Errorf("check investigation report: %w", reportErr)
	}
	if isReport {
		report, getErr := s.getInvestigationReport(ctx, versionID)
		if getErr != nil {
			return nil, getErr
		}
		return &rez.InvestigationOutputVersion{Report: report}, nil
	}

	lookupFinding := s.db.Client(ctx).InvestigationFindingVersion.Query().
		Where(invfv.ID(versionID), invfv.HasFindingWith(invf.InvestigationID(investigationID)))
	isFinding, findingErr := lookupFinding.Exist(ctx)
	if findingErr != nil {
		return nil, fmt.Errorf("check investigation finding version: %w", findingErr)
	}
	if isFinding {
		finding, getErr := s.getFindingVersion(ctx, investigationID, versionID)
		if getErr != nil {
			return nil, getErr
		}
		return &rez.InvestigationOutputVersion{Finding: finding}, nil
	}

	hypothesis, hypothesisErr := s.getHypothesisVersion(ctx, investigationID, versionID)
	if hypothesisErr != nil {
		if errors.Is(hypothesisErr, errs.ErrNotFound) {
			return nil, fmt.Errorf("%w: no output version %s in this investigation", errs.ErrNotFound, versionID)
		}
		return nil, hypothesisErr
	}
	return &rez.InvestigationOutputVersion{Hypothesis: hypothesis}, nil
}

func (s *InvestigationService) ListInvestigationFindings(ctx context.Context, params rez.ListInvestigationFindingsParams) (*ent.ListResult[ent.InvestigationFindingVersion], error) {
	current, currentErr := s.latestInvestigationFindingVersions(ctx, params.InvestigationID)
	if currentErr != nil {
		return nil, currentErr
	}
	page, pageSize := params.GetPage(), params.GetPageSize()
	start, end := s.outputPageBounds(len(current), page, pageSize)
	pageIDs := make([]uuid.UUID, 0, end-start)
	for _, version := range current[start:end] {
		pageIDs = append(pageIDs, version.ID)
	}

	queryPage := s.findingVersionsQuery(ctx, current).
		Where(invfv.IDIn(pageIDs...))
	versions, queryErr := queryPage.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("load investigation finding versions: %w", queryErr)
	}
	byID := make(map[uuid.UUID]*ent.InvestigationFindingVersion, len(versions))
	for _, version := range versions {
		byID[version.ID] = version
	}
	result := &ent.ListResult[ent.InvestigationFindingVersion]{
		Data:     make([]*ent.InvestigationFindingVersion, 0, len(pageIDs)),
		Page:     page,
		PageSize: pageSize,
		Total:    len(current),
	}
	for _, id := range pageIDs {
		result.Data = append(result.Data, byID[id])
	}
	return result, nil
}

func (s *InvestigationService) ListInvestigationHypotheses(ctx context.Context, params rez.ListInvestigationHypothesesParams) (*ent.ListResult[ent.InvestigationHypothesisVersion], error) {
	current, currentErr := s.latestInvestigationHypothesisVersions(ctx, params.InvestigationID)
	if currentErr != nil {
		return nil, currentErr
	}
	page, pageSize := params.GetPage(), params.GetPageSize()
	start, end := s.outputPageBounds(len(current), page, pageSize)
	return &ent.ListResult[ent.InvestigationHypothesisVersion]{
		Data:     current[start:end],
		Page:     page,
		PageSize: pageSize,
		Total:    len(current),
	}, nil
}

// orderOutputReferences orders references by what they cite, loading cited provider reads with their subject
// and integration.
func (s *InvestigationService) orderOutputReferences(q *ent.InvestigationOutputReferenceQuery) {
	q.Order(invor.ByKnowledgeEvidenceID(), invor.ByAgentProviderReadID()).
		WithProviderRead(func(q *ent.AgentProviderReadQuery) {
			q.Select(
				apr.FieldAgentSessionID,
				apr.FieldToolName,
				apr.FieldSubjectEntityID,
				apr.FieldInput,
				apr.FieldStatus,
				apr.FieldIntegrationID,
				apr.FieldRead,
				apr.FieldHighlight,
				apr.FieldHighlightPrunedAt,
			).
				WithSubjectEntity().
				WithIntegration()
		})
}

func (s *InvestigationService) investigationReportsQuery(ctx context.Context) *ent.InvestigationReportQuery {
	return s.db.Client(ctx).InvestigationReport.Query().
		WithAgentTurn().
		WithOutputReferences(s.orderOutputReferences)
}

func (s *InvestigationService) getInvestigationReport(ctx context.Context, id uuid.UUID) (*ent.InvestigationReport, error) {
	return s.investigationReportsQuery(ctx).
		Where(invr.ID(id)).
		Only(ctx)
}

// findingVersionsQuery loads finding versions with the edges rez.InvestigationOutputService documents.
// Incoming invalidation links are limited to those from the current versions.
func (s *InvestigationService) findingVersionsQuery(ctx context.Context, current []*ent.InvestigationFindingVersion) *ent.InvestigationFindingVersionQuery {
	currentIDs := make([]uuid.UUID, 0, len(current))
	for _, version := range current {
		currentIDs = append(currentIDs, version.ID)
	}
	return s.db.Client(ctx).InvestigationFindingVersion.Query().
		WithFinding().
		WithAgentTurn().
		WithOutputReferences(s.orderOutputReferences).
		WithOutgoingLinks(func(q *ent.InvestigationFindingVersionLinkQuery) {
			q.Order(invfvl.ByRelation(), invfvl.ByTargetVersionID())
		}).
		WithIncomingLinks(func(q *ent.InvestigationFindingVersionLinkQuery) {
			q.Where(invfvl.RelationEQ(invfvl.RelationInvalidates), invfvl.SourceVersionIDIn(currentIDs...)).
				Order(invfvl.BySourceVersionID())
		})
}

func (s *InvestigationService) getFindingVersion(ctx context.Context, investigationID, versionID uuid.UUID) (*ent.InvestigationFindingVersion, error) {
	current, currentErr := s.latestInvestigationFindingVersions(ctx, investigationID)
	if currentErr != nil {
		return nil, currentErr
	}
	queryVersion := s.findingVersionsQuery(ctx, current).
		Where(invfv.ID(versionID), invfv.HasFindingWith(invf.InvestigationID(investigationID)))
	version, queryErr := queryVersion.Only(ctx)
	if ent.IsNotFound(queryErr) {
		return nil, fmt.Errorf("%w: investigation finding version not found", errs.ErrNotFound)
	} else if queryErr != nil {
		return nil, fmt.Errorf("load investigation finding version: %w", queryErr)
	}
	return version, nil
}

func (s *InvestigationService) hypothesisVersionsQuery(ctx context.Context) *ent.InvestigationHypothesisVersionQuery {
	return s.db.Client(ctx).InvestigationHypothesisVersion.Query().
		WithHypothesis().
		WithAgentTurn().
		WithOutputReferences(s.orderOutputReferences)
}

func (s *InvestigationService) getHypothesisVersion(ctx context.Context, investigationID, versionID uuid.UUID) (*ent.InvestigationHypothesisVersion, error) {
	queryVersion := s.hypothesisVersionsQuery(ctx).
		Where(invhv.ID(versionID), invhv.HasHypothesisWith(invh.InvestigationID(investigationID)))
	version, queryErr := queryVersion.Only(ctx)
	if ent.IsNotFound(queryErr) {
		return nil, fmt.Errorf("%w: investigation hypothesis version not found", errs.ErrNotFound)
	} else if queryErr != nil {
		return nil, fmt.Errorf("load investigation hypothesis version: %w", queryErr)
	}
	return version, nil
}

func (s *InvestigationService) prepareInvestigationOutputWrite(ctx context.Context, invId, turnID uuid.UUID) (*ent.Investigation, *ent.AgentTurn, error) {
	client := s.db.Client(ctx)
	current, investigationErr := client.Investigation.Get(ctx, invId)
	if investigationErr != nil {
		if ent.IsNotFound(investigationErr) {
			return nil, nil, fmt.Errorf("%w: investigation not found", errs.ErrNotFound)
		}
		return nil, nil, fmt.Errorf("load investigation for output publication: %w", investigationErr)
	}

	queryTurn := client.AgentTurn.Query().
		Where(at.ID(turnID)).
		ForUpdate()
	turn, turnErr := queryTurn.Only(ctx)
	if turnErr != nil {
		if ent.IsNotFound(turnErr) {
			return nil, nil, fmt.Errorf("%w: agent turn not found", errs.ErrNotFound)
		}
		return nil, nil, fmt.Errorf("lock producing agent turn: %w", turnErr)
	}
	if turn.AgentSessionID != current.AgentSessionID {
		return nil, nil, fmt.Errorf("%w: agent turn does not belong to this investigation", errs.ErrConflict)
	}
	if turn.Status != at.StatusRunning {
		return nil, nil, fmt.Errorf("%w: output can only be published by a running turn", errs.ErrConflict)
	}
	return current, turn, nil
}

func (s *InvestigationService) findOrCreateInvestigationFinding(ctx context.Context, invId uuid.UUID, key string, inputID *uuid.UUID) (*ent.InvestigationFinding, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.InvestigationFinding, error) {
		lockKey := invId.String() + "\x1f" + key
		if lockErr := s.db.AcquireTxLocks(ctx, "investigation_output_finding", lockKey); lockErr != nil {
			return nil, fmt.Errorf("lock investigation finding identity: %w", lockErr)
		}

		queryExisting := s.db.Client(ctx).InvestigationFinding.Query().
			Where(invf.InvestigationID(invId), invf.Key(key))
		existing, queryExistingErr := queryExisting.Only(ctx)
		if queryExistingErr != nil && !ent.IsNotFound(queryExistingErr) {
			return nil, fmt.Errorf("load investigation finding identity: %w", queryExistingErr)
		} else if existing != nil {
			if inputID == nil && existing.UserInputID != nil || inputID != nil && (existing.UserInputID == nil || *existing.UserInputID != *inputID) {
				return nil, fmt.Errorf("%w: finding identity is already bound to another user input", errs.ErrConflict)
			}
			return existing, nil
		}

		createFinding := tx.InvestigationFinding.Create().
			SetInvestigationID(invId).
			SetKey(key).
			SetNillableUserInputID(inputID)
		created, saveErr := createFinding.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("create investigation finding identity: %w", saveErr)
		}
		return created, nil
	})
}

func (s *InvestigationService) findOrCreateInvestigationHypothesis(ctx context.Context, invId uuid.UUID, key string) (*ent.InvestigationHypothesis, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.InvestigationHypothesis, error) {
		lockKey := invId.String() + "\x1f" + key
		if lockErr := s.db.AcquireTxLocks(ctx, "investigation_output_hypothesis", lockKey); lockErr != nil {
			return nil, fmt.Errorf("lock investigation hypothesis identity: %w", lockErr)
		}
		queryHypothesis := tx.InvestigationHypothesis.Query().
			Where(invh.InvestigationID(invId), invh.Key(key))
		existing, queryErr := queryHypothesis.Only(ctx)
		if queryErr != nil && !ent.IsNotFound(queryErr) {
			return nil, fmt.Errorf("load investigation hypothesis identity: %w", queryErr)
		} else if existing != nil {
			return existing, nil
		}
		createHypothesis := tx.InvestigationHypothesis.Create().
			SetInvestigationID(invId).
			SetKey(key)
		created, saveErr := createHypothesis.Save(ctx)
		if saveErr != nil {
			return nil, fmt.Errorf("create investigation hypothesis identity: %w", saveErr)
		}
		return created, nil
	})
}

func (s *InvestigationService) normalizeInvestigationEvidenceIDs(ids []uuid.UUID) []uuid.UUID {
	normalized := append([]uuid.UUID{}, ids...)
	sort.Slice(normalized, func(i, j int) bool {
		return normalized[i].String() < normalized[j].String()
	})
	if len(normalized) < 2 {
		return normalized
	}
	unique := normalized[:1]
	for _, id := range normalized[1:] {
		if id != unique[len(unique)-1] {
			unique = append(unique, id)
		}
	}
	return unique
}

func (s *InvestigationService) normalizeFindingVersionReferences(refs []rez.InvestigationFindingVersionReference) []rez.InvestigationFindingVersionReference {
	normalized := make([]rez.InvestigationFindingVersionReference, 0, len(refs))
	for _, ref := range refs {
		ref.Relation = invfvl.Relation(strings.TrimSpace(string(ref.Relation)))
		normalized = append(normalized, ref)
	}
	sort.Slice(normalized, func(i, j int) bool {
		if normalized[i].Relation != normalized[j].Relation {
			return normalized[i].Relation < normalized[j].Relation
		}
		return normalized[i].VersionID.String() < normalized[j].VersionID.String()
	})
	if len(normalized) == 0 {
		return []rez.InvestigationFindingVersionReference{}
	}
	unique := normalized[:0]
	for _, ref := range normalized {
		if len(unique) == 0 || unique[len(unique)-1] != ref {
			unique = append(unique, ref)
		}
	}
	return unique
}

type (
	investigationReportFingerprintPayload struct {
		Text        string                               `json:"text"`
		Summary     string                               `json:"summary,omitempty"`
		EvidenceIDs []uuid.UUID                          `json:"evidence_ids"`
		NextChecks  []schematypes.InvestigationNextCheck `json:"next_checks,omitempty"`
	}

	findingVersionReferenceFingerprint struct {
		VersionID uuid.UUID       `json:"version_id"`
		Relation  invfvl.Relation `json:"relation"`
	}

	investigationFindingFingerprintPayload struct {
		Key               string                               `json:"key"`
		Title             string                               `json:"title"`
		Body              string                               `json:"body"`
		EvidenceIDs       []uuid.UUID                          `json:"evidence_ids"`
		FindingReferences []findingVersionReferenceFingerprint `json:"finding_references"`
	}

	investigationAnswerFingerprintPayload struct {
		Title             string                               `json:"title"`
		Body              string                               `json:"body"`
		EvidenceIDs       []uuid.UUID                          `json:"evidence_ids"`
		FindingReferences []findingVersionReferenceFingerprint `json:"finding_references"`
	}

	investigationHypothesisFingerprintPayload struct {
		Key           string       `json:"key"`
		Title         string       `json:"title"`
		Justification string       `json:"justification"`
		Status        invhv.Status `json:"status"`
		EvidenceIDs   []uuid.UUID  `json:"evidence_ids"`
	}

	investigationOutputFingerprintPayload struct {
		OutputType string `json:"output_type"`
		Identity   string `json:"identity"`
		Payload    any    `json:"payload"`
	}
)

func (s *InvestigationService) fingerprintFindingReferences(references []rez.InvestigationFindingVersionReference) []findingVersionReferenceFingerprint {
	fingerprints := make([]findingVersionReferenceFingerprint, 0, len(references))
	for _, reference := range references {
		fingerprints = append(fingerprints, findingVersionReferenceFingerprint{
			VersionID: reference.VersionID,
			Relation:  reference.Relation,
		})
	}
	return fingerprints
}

func (p *investigationOutputFingerprintPayload) Fingerprint() (string, error) {
	encoded, marshalErr := json.Marshal(p)
	if marshalErr != nil {
		return "", fmt.Errorf("marshal normalized payload: %w", marshalErr)
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

type investigationOutputRef struct {
	analysisID     uuid.UUID
	agentSessionID uuid.UUID

	reportID            *uuid.UUID
	findingVersionID    *uuid.UUID
	hypothesisVersionID *uuid.UUID
}

// saveInvestigationEvidenceIDs saves the citations. IDs that are provider reads of the investigation's agent
// session cite those reads, which must have succeeded, and their cited items are merged into their highlights;
// every other ID must be knowledge evidence, whose subject is included in the investigation's analysis. Provider
// reads are not graph subjects, so they add nothing to it.
func (s *InvestigationService) saveInvestigationEvidenceIDs(ctx context.Context, ref investigationOutputRef, ids []uuid.UUID, citedItems map[uuid.UUID][]schematypes.ProviderReadItem) error {
	if len(ids) == 0 {
		return nil
	}
	client := s.db.Client(ctx)
	queryReads := client.AgentProviderRead.Query().
		Where(apr.IDIn(ids...))
	reads, readsErr := queryReads.All(ctx)
	if readsErr != nil {
		return fmt.Errorf("load cited provider reads: %w", readsErr)
	}
	providerReadIDs := mapset.NewSet[uuid.UUID]()
	for _, read := range reads {
		if read.AgentSessionID != ref.agentSessionID {
			return fmt.Errorf("%w: provider read %s was made by another agent session", errs.ErrInvalidInput, read.ID)
		}
		if read.Status != apr.StatusSucceeded {
			return fmt.Errorf("%w: provider read %s has status %s, so it cannot be cited; cite only provider reads that returned a result", errs.ErrInvalidInput, read.ID, read.Status)
		}
		providerReadIDs.Add(read.ID)
		if items := citedItems[read.ID]; len(items) > 0 {
			highlight := make([]schematypes.ProviderReadItem, 0, rezai.MaxProviderReadHighlight)
			seen := mapset.NewSet[string]()
			for _, item := range slices.Concat(items, read.Highlight) {
				if len(highlight) == rezai.MaxProviderReadHighlight {
					break
				}
				if seen.Add(item.Ref) {
					highlight = append(highlight, item)
				}
			}
			updateHighlight := client.AgentProviderRead.UpdateOne(read).
				SetHighlight(highlight)
			if updateErr := updateHighlight.Exec(ctx); updateErr != nil {
				return fmt.Errorf("save provider read highlight: %w", updateErr)
			}
		}
	}
	evidenceIDs := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !providerReadIDs.Contains(id) {
			evidenceIDs = append(evidenceIDs, id)
		}
	}
	if includeErr := s.includeCitedEvidenceSubjects(ctx, ref.analysisID, evidenceIDs); includeErr != nil {
		return includeErr
	}

	return client.InvestigationOutputReference.
		MapCreateBulk(ids, func(c *ent.InvestigationOutputReferenceCreate, i int) {
			c.SetNillableReportID(ref.reportID)
			c.SetNillableFindingVersionID(ref.findingVersionID)
			c.SetNillableHypothesisVersionID(ref.hypothesisVersionID)
			if providerReadIDs.Contains(ids[i]) {
				c.SetAgentProviderReadID(ids[i])
			} else {
				c.SetKnowledgeEvidenceID(ids[i])
			}
		}).
		Exec(ctx)
}

// includeCitedEvidenceSubjects checks that each ID is knowledge evidence and includes its subject in the analysis.
func (s *InvestigationService) includeCitedEvidenceSubjects(ctx context.Context, analysisID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	queryEvidence := s.db.Client(ctx).KnowledgeEvidence.Query().
		Where(ke.IDIn(ids...)).
		WithSubjectAlias()
	evidence, evidenceErr := queryEvidence.All(ctx)
	if evidenceErr != nil {
		return fmt.Errorf("load cited evidence: %w", evidenceErr)
	}
	include := rez.IncludeSystemAnalysisSubjectsParams{AnalysisId: analysisID}
	cited := mapset.NewSet[uuid.UUID]()
	for _, item := range evidence {
		cited.Add(item.ID)
		alias := item.Edges.SubjectAlias
		if alias.EntityID != nil {
			include.EntityIds = append(include.EntityIds, *alias.EntityID)
		}
		if alias.RelationshipID != nil {
			include.RelationshipIds = append(include.RelationshipIds, *alias.RelationshipID)
		}
	}
	for _, id := range ids {
		if !cited.Contains(id) {
			return fmt.Errorf("%w: %s is not knowledge evidence or a provider read of this investigation", errs.ErrInvalidInput, id)
		}
	}
	if includeErr := s.analyses.IncludeSystemAnalysisSubjects(ctx, include); includeErr != nil {
		return fmt.Errorf("include cited subjects in the analysis: %w", includeErr)
	}
	return nil
}

func (s *InvestigationService) saveFindingVersionReferences(ctx context.Context, sourceID uuid.UUID, refs []rez.InvestigationFindingVersionReference) error {
	return s.db.Client(ctx).InvestigationFindingVersionLink.
		MapCreateBulk(refs, func(c *ent.InvestigationFindingVersionLinkCreate, i int) {
			c.SetSourceVersionID(sourceID)
			c.SetTargetVersionID(refs[i].VersionID)
			c.SetRelation(refs[i].Relation)
		}).
		Exec(ctx)
}

func (s *InvestigationService) latestInvestigationFindingVersions(ctx context.Context, invId uuid.UUID) ([]*ent.InvestigationFindingVersion, error) {
	queryVersions := s.db.Client(ctx).InvestigationFindingVersion.Query().
		Where(invfv.HasFindingWith(invf.InvestigationID(invId))).
		WithFinding().
		WithAgentTurn()
	versions, queryErr := queryVersions.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("list investigation finding versions: %w", queryErr)
	}
	latest := make(map[uuid.UUID]*ent.InvestigationFindingVersion)
	for _, version := range versions {
		turn := version.Edges.AgentTurn
		finding := version.Edges.Finding
		if turn == nil || finding == nil || !s.eligibleTurnStatus(turn.Status) {
			continue
		}
		current, hasCurrent := latest[finding.ID]
		if !hasCurrent || s.outputPublicationNewer(turn, version.CreatedAt, version.ID, current.Edges.AgentTurn, current.CreatedAt, current.ID) {
			latest[finding.ID] = version
		}
	}
	result := make([]*ent.InvestigationFindingVersion, 0, len(latest))
	for _, version := range latest {
		result = append(result, version)
	}
	sort.Slice(result, func(i, j int) bool {
		return s.outputPublicationNewer(result[i].Edges.AgentTurn, result[i].CreatedAt, result[i].ID, result[j].Edges.AgentTurn, result[j].CreatedAt, result[j].ID)
	})
	return result, nil
}

func (s *InvestigationService) latestInvestigationHypothesisVersions(ctx context.Context, invId uuid.UUID) ([]*ent.InvestigationHypothesisVersion, error) {
	queryVersions := s.hypothesisVersionsQuery(ctx).
		Where(invhv.HasHypothesisWith(invh.InvestigationID(invId)))
	versions, queryErr := queryVersions.All(ctx)
	if queryErr != nil {
		return nil, fmt.Errorf("list investigation hypothesis versions: %w", queryErr)
	}
	latest := make(map[uuid.UUID]*ent.InvestigationHypothesisVersion)
	for _, version := range versions {
		turn := version.Edges.AgentTurn
		hypothesis := version.Edges.Hypothesis
		if turn == nil || hypothesis == nil || !s.eligibleTurnStatus(turn.Status) {
			continue
		}
		current, hasCurrent := latest[hypothesis.ID]
		if !hasCurrent || s.outputPublicationNewer(turn, version.CreatedAt, version.ID, current.Edges.AgentTurn, current.CreatedAt, current.ID) {
			latest[hypothesis.ID] = version
		}
	}
	result := make([]*ent.InvestigationHypothesisVersion, 0, len(latest))
	for _, version := range latest {
		result = append(result, version)
	}
	sort.Slice(result, func(i, j int) bool {
		return s.outputPublicationNewer(result[i].Edges.AgentTurn, result[i].CreatedAt, result[i].ID, result[j].Edges.AgentTurn, result[j].CreatedAt, result[j].ID)
	})
	return result, nil
}

func (s *InvestigationService) eligibleTurnStatus(status at.Status) bool {
	return status == at.StatusRunning || status == at.StatusCompleted
}

func (s *InvestigationService) outputPublicationNewer(leftTurn *ent.AgentTurn, leftCreatedAt time.Time, leftID uuid.UUID, rightTurn *ent.AgentTurn, rightCreatedAt time.Time, rightID uuid.UUID) bool {
	if leftTurn.Sequence != rightTurn.Sequence {
		return leftTurn.Sequence > rightTurn.Sequence
	}
	if !leftCreatedAt.Equal(rightCreatedAt) {
		return leftCreatedAt.After(rightCreatedAt)
	}
	return leftID.String() > rightID.String()
}

func (s *InvestigationService) outputPageBounds(total, page, pageSize int) (int, int) {
	if total == 0 || page <= 0 || pageSize <= 0 || page-1 > total/pageSize {
		return total, total
	}
	start := (page - 1) * pageSize
	if start >= total {
		return total, total
	}
	end := min(start+pageSize, total)
	return start, end
}
