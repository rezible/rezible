package db

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	"github.com/rezible/rezible/ent/situation"
)

// incidentMilestoneLifecycle is the lifecycle every milestone write to an existing incident runs, whether it
// comes from incident management or from an observed incident: it locks the incident, checks the change, and
// applies its effects on the incident's response state, retrospective and situations.
type incidentMilestoneLifecycle struct {
	db             rez.Database
	msgs           rez.MessageQueue
	situations     rez.SituationService
	retrospectives rez.RetrospectiveService
}

// lockIncidentMilestones locks the incident row, so milestone writes to one incident are checked in turn, and
// returns the locked incident with its milestones.
func (l *incidentMilestoneLifecycle) lockIncidentMilestones(ctx context.Context, tx *ent.Client, incidentID uuid.UUID) (*ent.Incident, ent.IncidentMilestones, error) {
	lockIncident := tx.Incident.Query().
		Where(incident.ID(incidentID)).
		ForUpdate()
	inc, lockErr := lockIncident.Only(ctx)
	if lockErr != nil {
		return nil, nil, fmt.Errorf("lock incident: %w", lockErr)
	}
	milestones, queryErr := tx.IncidentMilestone.Query().Where(im.IncidentID(incidentID)).All(ctx)
	if queryErr != nil {
		return nil, nil, fmt.Errorf("query incident milestones: %w", queryErr)
	}
	return inc, milestones, nil
}

// addMilestone checks and writes the milestone at its timestamp, then applies the change's effects. before are
// the milestones returned by lockIncidentMilestones in the same transaction.
func (l *incidentMilestoneLifecycle) addMilestone(ctx context.Context, tx *ent.Client, before ent.IncidentMilestones, params rez.AddIncidentMilestoneParams) (*ent.IncidentMilestone, error) {
	added := &ent.IncidentMilestone{
		ID:         im.DefaultID(),
		IncidentID: params.IncidentID,
		Kind:       params.Kind,
		Timestamp:  params.Timestamp,
	}
	after := append(ent.IncidentMilestones{added}, before...)
	if checkErr := l.checkMilestoneChange(before, after); checkErr != nil {
		return nil, checkErr
	}

	create := tx.IncidentMilestone.Create().
		SetID(added.ID).
		SetIncidentID(params.IncidentID).
		SetKind(params.Kind).
		SetTimestamp(params.Timestamp).
		SetDescription(params.Description).
		SetNillableUserID(params.UserID).
		SetSource(params.Source)
	created, createErr := create.Save(ctx)
	if createErr != nil {
		return nil, fmt.Errorf("create incident milestone: %w", createErr)
	}
	if afterErr := l.afterMilestoneChange(ctx, before, after, created, true); afterErr != nil {
		return nil, afterErr
	}
	return created, nil
}

// reopens reports whether adding the milestone would take a resolved incident back to unresolved.
func (l *incidentMilestoneLifecycle) reopens(before ent.IncidentMilestones, params rez.AddIncidentMilestoneParams) bool {
	stateBefore, _ := l.responseState(before)
	added := &ent.IncidentMilestone{Kind: params.Kind, Timestamp: params.Timestamp}
	stateAfter, _ := l.responseState(append(ent.IncidentMilestones{added}, before...))
	return stateBefore == incident.ResponseStateResolved && stateAfter != incident.ResponseStateResolved
}

// checkMilestoneChange keeps recorded resolutions where they are, and keeps a resolution after the impacts and
// mitigations it resolves. A resolved incident's response changes only by an impact recorded after its
// resolution, which reopens it.
func (l *incidentMilestoneLifecycle) checkMilestoneChange(before, after ent.IncidentMilestones) error {
	stateBefore, _ := l.responseState(before)
	stateAfter, _ := l.responseState(after)
	timestampsBefore := make(map[uuid.UUID]time.Time, len(before))
	for _, milestone := range before {
		timestampsBefore[milestone.ID] = milestone.Timestamp
	}
	var added ent.IncidentMilestones
	for _, milestone := range after {
		at, existed := timestampsBefore[milestone.ID]
		if !existed {
			added = append(added, milestone)
		} else if milestone.Kind == im.KindResolution && !milestone.Timestamp.Equal(at) {
			return errResolutionMoved
		}
	}
	addsResolution := slices.ContainsFunc(added, func(milestone *ent.IncidentMilestone) bool {
		return milestone.Kind == im.KindResolution
	})

	if stateBefore != incident.ResponseStateResolved {
		if addsResolution && stateAfter != incident.ResponseStateResolved {
			return errResolutionNotLatest
		}
		return nil
	}
	if addsResolution {
		return errIncidentResolved
	}
	reopens := len(added) == 1 && added[0].Kind == im.KindImpact
	if stateAfter != incident.ResponseStateResolved && !reopens {
		return errIncidentResolved
	}
	return nil
}

// afterMilestoneChange stores the incident's response state. Whenever the incident becomes resolved, it creates
// the retrospective if there is none and closes the declared situation. Whenever the incident becomes resolved or
// reopens, it refreshes every linked situation, open or closed. It lets the linked situations re-evaluate, and
// publishes the milestone.
func (l *incidentMilestoneLifecycle) afterMilestoneChange(ctx context.Context, before, after ent.IncidentMilestones, milestone *ent.IncidentMilestone, created bool) error {
	state, resolvedAt := l.responseState(after)
	update := l.db.Client(ctx).Incident.UpdateOneID(milestone.IncidentID).
		SetResponseState(state)
	if resolvedAt == nil {
		update.ClearResolvedAt()
	} else {
		update.SetResolvedAt(*resolvedAt)
	}
	if updateErr := update.Exec(ctx); updateErr != nil {
		return fmt.Errorf("update incident response state: %w", updateErr)
	}
	stateBefore, _ := l.responseState(before)
	wasResolved := stateBefore == incident.ResponseStateResolved
	isResolved := state == incident.ResponseStateResolved

	if isResolved && !wasResolved {
		if _, retroErr := l.retrospectives.CreateForIncident(ctx, milestone.IncidentID); retroErr != nil {
			return fmt.Errorf("create incident retrospective: %w", retroErr)
		}
		if closeErr := l.situations.CloseDeclaredSituation(ctx, milestone.IncidentID); closeErr != nil {
			return fmt.Errorf("close declared situation: %w", closeErr)
		}
	}
	if isResolved != wasResolved {
		if publishErr := l.republishLinkedSituations(ctx, milestone.IncidentID); publishErr != nil {
			return publishErr
		}
	}
	if syncErr := l.situations.SyncIncidentLinks(ctx, milestone.IncidentID, rez.IncidentSituationLinkChanges{}); syncErr != nil {
		return fmt.Errorf("sync incident situations: %w", syncErr)
	}
	updatedEvent := rez.EventOnIncidentMilestoneUpdated{
		Created:     created,
		IncidentId:  milestone.IncidentID,
		MilestoneId: milestone.ID,
	}
	if publishErr := l.msgs.Publish(ctx, updatedEvent); publishErr != nil {
		return fmt.Errorf("publish incident milestone update: %w", publishErr)
	}
	return nil
}

// republishLinkedSituations publishes an update for every situation linked to the incident, including closed
// ones: a change of resolution lets closed situations show it; evaluation may publish nothing for them.
func (l *incidentMilestoneLifecycle) republishLinkedSituations(ctx context.Context, incidentID uuid.UUID) error {
	queryLinked := l.db.Client(ctx).Situation.Query().
		Where(situation.HasIncidentsWith(incident.ID(incidentID)))
	linkedIDs, linkedErr := queryLinked.IDs(ctx)
	if linkedErr != nil {
		return fmt.Errorf("query incident situations: %w", linkedErr)
	}
	for _, situationID := range linkedIDs {
		if publishErr := l.msgs.Publish(ctx, rez.EventOnSituationUpdated{SituationID: situationID}); publishErr != nil {
			return fmt.Errorf("publish situation update: %w", publishErr)
		}
	}
	return nil
}

// responseState is resolved at the newest resolution's time while no impact or mitigation is after it. Otherwise
// the newest impact or mitigation decides: mitigated for a mitigation, started for an impact, which also reopens
// a resolved incident, or when there is neither.
func (l *incidentMilestoneLifecycle) responseState(milestones ent.IncidentMilestones) (incident.ResponseState, *time.Time) {
	latest := milestones.GetLatest(im.KindImpact, im.KindMitigation)
	if resolution := milestones.GetLatest(im.KindResolution); resolution != nil {
		if latest == nil || !latest.Timestamp.After(resolution.Timestamp) {
			return incident.ResponseStateResolved, &resolution.Timestamp
		}
	}
	if latest != nil && latest.Kind == im.KindMitigation {
		return incident.ResponseStateMitigated, nil
	}
	return incident.ResponseStateStarted, nil
}
