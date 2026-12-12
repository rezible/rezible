package db

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"

	mapset "github.com/deckarep/golang-set/v2"
	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	ic "github.com/rezible/rezible/ent/incidentchange"
	ov "github.com/rezible/rezible/ent/outcomeverification"
	sit "github.com/rezible/rezible/ent/situation"
)

// maxIncidentBriefDeploymentChecks is how many unlinked deployments the next checks name.
const maxIncidentBriefDeploymentChecks = 3

const (
	// maxIncidentBriefLearnings is how many learnings an incident's brief lists.
	maxIncidentBriefLearnings = 5
	// maxIncidentBriefWatches is how many watches an incident's brief lists for each situation.
	maxIncidentBriefWatches = 3
)

// IncidentBriefService composes an incident's live resolution brief from what is stored: the summaries of its
// linked situations, which their briefs already hold, their watches, precedents recalled for their
// services, its actions and its change links. The incident page and its chat details message show it.
type IncidentBriefService struct {
	db        rez.Database
	incidents rez.IncidentDetailsService
	briefs    rez.SituationBriefService
	outcomes  rez.OutcomeVerificationService
	reports   rez.WatchService
	learnings rez.OperationalLearningService
}

func NewIncidentBriefService(db rez.Database, incidents rez.IncidentDetailsService, briefs rez.SituationBriefService, outcomes rez.OutcomeVerificationService, reports rez.WatchService, learnings rez.OperationalLearningService) (*IncidentBriefService, error) {
	service := &IncidentBriefService{
		db:        db,
		incidents: incidents,
		briefs:    briefs,
		outcomes:  outcomes,
		reports:   reports,
		learnings: learnings,
	}
	return service, nil
}

func (s *IncidentBriefService) GetIncidentBrief(ctx context.Context, incidentID uuid.UUID) (*rez.IncidentBrief, error) {
	inc, incidentErr := s.incidents.GetIncident(ctx, incident.ID(incidentID))
	if incidentErr != nil {
		return nil, fmt.Errorf("get incident: %w", incidentErr)
	}
	brief := &rez.IncidentBrief{Incident: inc}

	linked := slices.Clone(inc.Edges.Situations)
	slices.SortFunc(linked, func(a, b *ent.Situation) int {
		if byOpened := b.OpenedAt.Compare(a.OpenedAt); byOpened != 0 {
			return byOpened
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	for _, situation := range linked {
		summary, summaryErr := s.briefs.GetSituationSummary(ctx, situation.ID)
		if summaryErr != nil {
			return nil, fmt.Errorf("get situation summary: %w", summaryErr)
		}
		outcomes, outcomesErr := s.outcomes.ListSituationOutcomes(ctx, situation.ID)
		if outcomesErr != nil {
			return nil, fmt.Errorf("list situation outcomes: %w", outcomesErr)
		}
		situationID := situation.ID
		params := rez.ListWatchOutcomesParams{SituationID: &situationID, Limit: maxIncidentBriefWatches}
		reports, reportsErr := s.reports.ListWatchOutcomes(ctx, params)
		if reportsErr != nil {
			return nil, fmt.Errorf("list situation watch outcomes: %w", reportsErr)
		}
		linkedBrief := rez.IncidentBriefSituation{Summary: summary, Outcomes: outcomes, Watches: reports}
		brief.Situations = append(brief.Situations, linkedBrief)
	}
	if learningsErr := s.addLearnings(ctx, brief); learningsErr != nil {
		return nil, learningsErr
	}

	actions, actionsErr := s.incidents.ListIncidentActions(ctx, incidentID)
	if actionsErr != nil {
		return nil, fmt.Errorf("list incident actions: %w", actionsErr)
	}
	brief.Actions = actions
	changes, changesErr := s.incidents.ListIncidentChanges(ctx, incidentID)
	if changesErr != nil {
		return nil, fmt.Errorf("list incident changes: %w", changesErr)
	}
	brief.Changes = changes
	brief.ChangeLabels = make(map[uuid.UUID]string, len(changes))
	for _, change := range changes {
		brief.ChangeLabels[change.ID] = s.changeLabel(change)
	}
	brief.NextChecks = s.nextChecks(brief)
	return brief, nil
}

// addLearnings lists the learnings the summarized situations are evidence for, then the precedents recalled
// for their services in each situation's environment, each once, up to the limit.
func (s *IncidentBriefService) addLearnings(ctx context.Context, brief *rez.IncidentBrief) error {
	seen := mapset.NewThreadUnsafeSet[uuid.UUID]()
	add := func(learning *ent.OperationalLearning) {
		if !seen.Add(learning.ID) {
			return
		}
		if len(brief.Learnings) == maxIncidentBriefLearnings {
			brief.LearningsCut = true
			return
		}
		brief.Learnings = append(brief.Learnings, learning)
	}
	var environmentIDs []uuid.UUID
	servicesByEnvironment := make(map[uuid.UUID]mapset.Set[uuid.UUID])
	for _, linked := range brief.Situations {
		for _, learning := range linked.Summary.Learnings {
			add(learning)
		}
		environmentID := linked.Summary.Situation.EnvironmentID
		services, known := servicesByEnvironment[environmentID]
		if !known {
			services = mapset.NewThreadUnsafeSet[uuid.UUID]()
			servicesByEnvironment[environmentID] = services
			environmentIDs = append(environmentIDs, environmentID)
		}
		for _, service := range linked.Summary.Brief.Services {
			services.Add(service.Entity.ID)
		}
	}
	for _, environmentID := range environmentIDs {
		services := servicesByEnvironment[environmentID]
		if services.Cardinality() == 0 {
			continue
		}
		serviceIDs := services.ToSlice()
		slices.SortFunc(serviceIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		params := rez.RecallOperationalMemoryParams{
			EntityIDs:     serviceIDs,
			EnvironmentID: &environmentID,
			Limit:         maxIncidentBriefLearnings,
		}
		recalled, recallErr := s.learnings.RecallOperationalMemory(ctx, params)
		if recallErr != nil {
			return fmt.Errorf("recall operational memory: %w", recallErr)
		}
		for _, learning := range recalled.Learnings {
			add(learning.Learning)
		}
		if recalled.Cut {
			brief.LearningsCut = true
		}
	}
	return nil
}

// nextChecks are the checks that would move the incident toward resolution, from its stored state, most useful
// first: situations still to investigate, change links to confirm or ship, deployments nobody has looked at,
// recovery after an applied fix, and actions still to record.
func (s *IncidentBriefService) nextChecks(brief *rez.IncidentBrief) []string {
	inc := brief.Incident
	resolved := inc.ResponseState == incident.ResponseStateResolved
	var checks []string
	if len(brief.Situations) == 0 {
		checks = append(checks, "Link the situation this incident is about, so it is investigated.")
	}
	for _, linked := range brief.Situations {
		situation := linked.Summary.Situation
		if situation.ClosedAt != nil || situation.InvestigationID != nil {
			continue
		}
		reason := situation.InvestigationNotStartedReason
		if reason != nil && *reason == sit.InvestigationNotStartedReasonBudget {
			checks = append(checks, fmt.Sprintf("%s has no investigation: this month's AI budget is used up. Check its evidence by hand.", situation.Reference()))
			continue
		}
		checks = append(checks, fmt.Sprintf("Start the investigation of %s.", situation.Reference()))
	}

	linkedPoints := mapset.NewThreadUnsafeSet[uuid.UUID]()
	hasAppliedFix := false
	for _, change := range brief.Changes {
		if change.ChangePointID != nil {
			linkedPoints.Add(*change.ChangePointID)
		}
		label := brief.ChangeLabels[change.ID]
		switch {
		case change.Role == ic.RoleCandidate:
			checks = append(checks, fmt.Sprintf("Confirm whether %s contributed, then mark it contributing or remove it.", label))
		case change.Role == ic.RoleFix && change.ChangeProposalID != nil && !resolved:
			checks = append(checks, fmt.Sprintf("Ship the planned fix %s, then link its rollout as a fix.", label))
		case change.Role == ic.RoleFix && change.ChangePointID != nil:
			hasAppliedFix = true
		}
	}

	deploymentChecks := 0
	for _, linked := range brief.Situations {
		situation := linked.Summary.Situation
		for _, service := range linked.Summary.Brief.Changes.Services {
			for _, deployment := range service.Deployments {
				if deploymentChecks == maxIncidentBriefDeploymentChecks {
					break
				}
				if !s.linkableDeployment(deployment) || !linkedPoints.Add(deployment.Deployment.ChangePoint.ID) {
					continue
				}
				deploymentChecks++
				label := s.deploymentLabel(linked.Summary.Brief, service.ServiceEntityID, deployment)
				checks = append(checks, fmt.Sprintf("Check the deployment %s, %s, and link it if it matters.", label, s.deploymentTiming(deployment, situation)))
			}
		}
	}

	if hasAppliedFix && !s.anyRecovered(brief) {
		checks = append(checks, fmt.Sprintf("Confirm that %s recovered after the applied fix.", s.environmentsLabel(brief)))
	}
	if len(brief.Actions) == 0 && !resolved {
		checks = append(checks, "Record what responders have done, so it can be judged what helped recovery.")
	}
	return checks
}

// linkableDeployment reports whether the deployment reached the situation's running copy, or may have: the
// deployments the brief offers to link, before the situation opened or after.
func (s *IncidentBriefService) linkableDeployment(deployment rez.ServiceDeployment) bool {
	return deployment.Relation == rez.EnvironmentScopeSame || deployment.Relation == rez.EnvironmentScopeMayOverlap
}

// deploymentTiming says when the deployment started relative to the situation, and where it landed when that
// may not be the situation's running copy.
func (s *IncidentBriefService) deploymentTiming(deployment rez.ServiceDeployment, situation *ent.Situation) string {
	timing := "which started before " + situation.Reference() + " opened"
	if deployment.AfterOpened {
		timing = "which started after " + situation.Reference() + " opened"
	}
	if deployment.Relation == rez.EnvironmentScopeMayOverlap {
		timing += " in a segment that may overlap"
	}
	return timing
}

// environmentsLabel names the environments of the linked situations, each once, in their order.
func (s *IncidentBriefService) environmentsLabel(brief *rez.IncidentBrief) string {
	var names []string
	for _, linked := range brief.Situations {
		environment := linked.Summary.Situation.Edges.Environment
		if environment != nil && !slices.Contains(names, environment.DisplayName) {
			names = append(names, environment.DisplayName)
		}
	}
	switch len(names) {
	case 0:
		return "the affected environment"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// anyRecovered reports whether a linked situation's measured or stated recovery is recovered.
func (s *IncidentBriefService) anyRecovered(brief *rez.IncidentBrief) bool {
	for _, linked := range brief.Situations {
		for _, verification := range linked.Outcomes.Verifications {
			if verification.RecoveryVerdict == ov.RecoveryVerdictRecovered {
				return true
			}
		}
	}
	return false
}

// changeLabel names the linked change for people: a proposal by number and title, a runtime change by its
// subjects and version.
func (s *IncidentBriefService) changeLabel(change *ent.IncidentChange) string {
	if proposal := change.Edges.ChangeProposal; proposal != nil {
		return fmt.Sprintf("#%d %q", proposal.Number, proposal.Title)
	}
	point := change.Edges.ChangePoint
	if point == nil {
		return "the linked change"
	}
	names := mapset.NewThreadUnsafeSet[string]()
	for _, involvement := range point.Edges.Involvement {
		alias := involvement.Edges.SubjectAlias
		if alias != nil && alias.Edges.Entity != nil && alias.Edges.Entity.State.DisplayName != "" {
			names.Add(alias.Edges.Entity.State.DisplayName)
		}
	}
	sorted := names.ToSlice()
	slices.Sort(sorted)
	label := point.Kind
	if len(sorted) > 0 {
		label += " of " + strings.Join(sorted, ", ")
	}
	if details := point.Edges.DeploymentDetails; details != nil {
		if details.VersionLabel != nil && *details.VersionLabel != "" {
			label += " " + *details.VersionLabel
		} else if details.RevisionSha != nil && len(*details.RevisionSha) >= 7 {
			label += " " + (*details.RevisionSha)[:7]
		}
	}
	return label
}

// deploymentLabel names a deployment of one of the brief's services by service and version.
func (s *IncidentBriefService) deploymentLabel(brief *rez.SituationBrief, serviceID uuid.UUID, deployment rez.ServiceDeployment) string {
	label := "of the service"
	for _, service := range brief.Services {
		if service.Entity.ID == serviceID && service.Entity.State.DisplayName != "" {
			label = "of " + service.Entity.State.DisplayName
		}
	}
	if deployment.Version != "" {
		return label + " " + deployment.Version
	}
	if len(deployment.Sha) >= 7 {
		return label + " " + deployment.Sha[:7]
	}
	return label
}
