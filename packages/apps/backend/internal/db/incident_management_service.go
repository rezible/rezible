package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
	im "github.com/rezible/rezible/ent/incidentmilestone"
	ira "github.com/rezible/rezible/ent/incidentroleassignment"
	"github.com/rezible/rezible/ent/sequencecounter"
	"github.com/rezible/rezible/pkg/errs"
)

var (
	errIncidentNeedsTitle    = errs.New(errs.CodeInvalidInput, "An incident needs a title.")
	errIncidentManagementOff = errs.New(errs.CodeConflict, "Incident management is off for this organization.")
	errIncidentResolved      = errs.New(errs.CodeConflict, "This incident is resolved. Its response can't change.")
	errResolutionNotLatest   = errs.New(errs.CodeConflict, "The resolution can't be before an impact or mitigation.")
	errResolutionMoved       = errs.New(errs.CodeConflict, "A recorded resolution can't be moved.")
)

// IncidentManagementService runs incident response: declaring, milestones and roles. Declaring and reopening need
// incident management on, checked inside their transaction, so incidents already managed in Rezible can still be
// worked and corrected after it is turned off. Every write rejects incidents observed from an external tool.
type IncidentManagementService struct {
	db         rez.Database
	msgs       rez.MessageQueue
	orgs       rez.OrganizationService
	situations rez.SituationService
	details    rez.IncidentDetailsService
	analyses   rez.SystemAnalysisService
	milestones *incidentMilestoneLifecycle
}

func NewIncidentManagementService(db rez.Database, msgs rez.MessageQueue, orgs rez.OrganizationService, situations rez.SituationService, retrospectives rez.RetrospectiveService, details rez.IncidentDetailsService, analyses rez.SystemAnalysisService) (*IncidentManagementService, error) {
	svc := &IncidentManagementService{
		db:         db,
		msgs:       msgs,
		orgs:       orgs,
		situations: situations,
		details:    details,
		analyses:   analyses,
		milestones: &incidentMilestoneLifecycle{
			db:             db,
			msgs:           msgs,
			situations:     situations,
			retrospectives: retrospectives,
		},
	}
	return svc, nil
}

func (s *IncidentManagementService) checkEnabled(ctx context.Context) error {
	enabled, enabledErr := s.orgs.IsIncidentManagementEnabled(ctx)
	if enabledErr != nil {
		return enabledErr
	}
	if !enabled {
		return errIncidentManagementOff
	}
	return nil
}

// lockIncidentManagement serializes the transaction with changes of the preference, which take the same lock, so
// nothing the preference blocks happens after it is turned off.
func (s *IncidentManagementService) lockIncidentManagement(ctx context.Context, tx *ent.Client) error {
	orgID, orgErr := tx.Organization.Query().OnlyID(ctx)
	if orgErr != nil {
		return fmt.Errorf("query organization: %w", orgErr)
	}
	if lockErr := s.db.AcquireTxLocks(ctx, "incident_management", orgID.String()); lockErr != nil {
		return fmt.Errorf("lock incident management: %w", lockErr)
	}
	return nil
}

// Declare declares the incident with its analysis and links its situations. Declared without one, the incident
// gets a situation created for it from a report of the incident by the declarer, raised with its investigation
// started, so every declared incident is investigated through a situation.
func (s *IncidentManagementService) Declare(ctx context.Context, params rez.DeclareIncidentParams) (*ent.Incident, error) {
	title := strings.TrimSpace(params.Title)
	if title == "" {
		return nil, errIncidentNeedsTitle
	}
	if params.DeclaredByID == uuid.Nil {
		return nil, fmt.Errorf("%w: an incident needs its declarer", errs.ErrInvalidInput)
	}
	id, txErr := ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (uuid.UUID, error) {
		if lockErr := s.lockIncidentManagement(ctx, tx); lockErr != nil {
			return uuid.Nil, lockErr
		}
		if enabledErr := s.checkEnabled(ctx); enabledErr != nil {
			return uuid.Nil, enabledErr
		}

		number, numberErr := tx.SequenceCounter.Next(ctx, sequencecounter.KindIncident)
		if numberErr != nil {
			return uuid.Nil, fmt.Errorf("allocate incident number: %w", numberErr)
		}
		analysis, analysisErr := tx.SystemAnalysis.Create().Save(ctx)
		if analysisErr != nil {
			return uuid.Nil, fmt.Errorf("create incident analysis: %w", analysisErr)
		}
		create := tx.Incident.Create().
			SetNumber(number).
			SetSystemAnalysisID(analysis.ID).
			SetTitle(title).
			SetSummary(params.Summary).
			SetNillableSeverityID(params.SeverityID).
			SetNillableTypeID(params.TypeID).
			SetOpenedAt(time.Now()).
			SetDeclaredByID(params.DeclaredByID).
			AddFieldSelectionIDs(params.FieldOptionIDs...).
			AddTagAssignmentIDs(params.TagIDs...)
		created, createErr := create.Save(ctx)
		if createErr != nil {
			return uuid.Nil, fmt.Errorf("create incident: %w", createErr)
		}

		situationIDs := params.SituationIDs
		if len(situationIDs) == 0 {
			reportParams := rez.ReportSituationParams{
				Title:              title,
				Description:        params.Summary,
				EnvironmentID:      params.EnvironmentID,
				ServiceEntityID:    params.ServiceEntityID,
				DeclaredIncidentID: &created.ID,
			}
			reported, reportErr := s.situations.ReportSituation(ctx, reportParams)
			if reportErr != nil {
				return uuid.Nil, reportErr
			}
			situationIDs = []uuid.UUID{reported.ID}
		}
		links := rez.IncidentSituationLinkChanges{Added: situationIDs}
		if syncErr := s.situations.SyncIncidentLinks(ctx, created.ID, links); syncErr != nil {
			return uuid.Nil, fmt.Errorf("link incident situations: %w", syncErr)
		}
		if publishErr := s.msgs.Publish(ctx, rez.EventOnIncidentUpdated{Created: true, IncidentId: created.ID}); publishErr != nil {
			return uuid.Nil, fmt.Errorf("publish incident update: %w", publishErr)
		}
		return created.ID, nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return s.details.GetIncident(ctx, incident.ID(id))
}

// AddMilestone records the milestone. Reopening a resolved incident, by an impact after its resolution, needs
// incident management on; any other milestone of a managed incident can be recorded while it is off.
func (s *IncidentManagementService) AddMilestone(ctx context.Context, params rez.AddIncidentMilestoneParams) (*ent.IncidentMilestone, error) {
	if kindErr := im.KindValidator(params.Kind); kindErr != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrInvalidInput, kindErr)
	}
	if params.Timestamp.IsZero() {
		params.Timestamp = time.Now()
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.IncidentMilestone, error) {
		// Only an impact can reopen. Its preference lock is taken before the incident row lock, in the order
		// Declare and preference changes use, so they can't deadlock.
		if params.Kind == im.KindImpact {
			if lockErr := s.lockIncidentManagement(ctx, tx); lockErr != nil {
				return nil, lockErr
			}
		}
		inc, before, lockErr := s.milestones.lockIncidentMilestones(ctx, tx, params.IncidentID)
		if lockErr != nil {
			return nil, lockErr
		}
		if inc.IsExternalResource() {
			return nil, errExternalIncident
		}
		if s.milestones.reopens(before, params) {
			if enabledErr := s.checkEnabled(ctx); enabledErr != nil {
				return nil, enabledErr
			}
		}
		return s.milestones.addMilestone(ctx, tx, before, params)
	})
}

func (s *IncidentManagementService) UpdateMilestone(ctx context.Context, id uuid.UUID, params rez.UpdateIncidentMilestoneParams) (*ent.IncidentMilestone, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.IncidentMilestone, error) {
		incidentID, queryErr := tx.IncidentMilestone.Query().Where(im.ID(id)).QueryIncident().OnlyID(ctx)
		if queryErr != nil {
			return nil, fmt.Errorf("query milestone incident: %w", queryErr)
		}
		inc, before, lockErr := s.milestones.lockIncidentMilestones(ctx, tx, incidentID)
		if lockErr != nil {
			return nil, lockErr
		}
		if inc.IsExternalResource() {
			return nil, errExternalIncident
		}
		after := make(ent.IncidentMilestones, len(before))
		for i, milestone := range before {
			after[i] = milestone
			if milestone.ID == id && params.Timestamp != nil {
				changed := *milestone
				changed.Timestamp = *params.Timestamp
				after[i] = &changed
			}
		}
		if checkErr := s.milestones.checkMilestoneChange(before, after); checkErr != nil {
			return nil, checkErr
		}

		update := tx.IncidentMilestone.UpdateOneID(id).
			SetNillableTimestamp(params.Timestamp).
			SetNillableDescription(params.Description)
		updated, updateErr := update.Save(ctx)
		if updateErr != nil {
			return nil, fmt.Errorf("update incident milestone: %w", updateErr)
		}
		if afterErr := s.milestones.afterMilestoneChange(ctx, before, after, updated, false); afterErr != nil {
			return nil, afterErr
		}
		return updated, nil
	})
}

// RecordIncidentAction records an action taken in the incident's analysis. Like the investigation's other writes,
// it is available on external incidents and while incident management is off.
func (s *IncidentManagementService) RecordIncidentAction(ctx context.Context, incidentID uuid.UUID, params rez.RecordIncidentActionParams) (*ent.SystemAnalysisEntry, error) {
	action, actionErr := newRecordedAction(ctx, params)
	if actionErr != nil {
		return nil, actionErr
	}
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.SystemAnalysisEntry, error) {
		// The incident row lock makes a retry with the same reference wait for the first and return its entry.
		lockIncident := tx.Incident.Query().
			Where(incident.ID(incidentID)).
			ForUpdate()
		inc, lockErr := lockIncident.Only(ctx)
		if lockErr != nil {
			return nil, fmt.Errorf("lock incident: %w", lockErr)
		}
		retried, retryErr := action.retried(ctx, tx, inc.SystemAnalysisID)
		if retryErr != nil || retried != nil {
			return retried, retryErr
		}
		saved, saveErr := s.analyses.SetSystemAnalysisEntry(ctx, uuid.Nil, action.entry(inc.SystemAnalysisID))
		if saveErr != nil {
			return nil, fmt.Errorf("record incident action: %w", saveErr)
		}
		if publishErr := s.msgs.Publish(ctx, rez.EventOnIncidentUpdated{IncidentId: incidentID}); publishErr != nil {
			return nil, fmt.Errorf("publish incident update: %w", publishErr)
		}
		return saved, nil
	})
}

// SetRoleAssignment assigns the role to the user. Assigning a role the user already holds returns the existing
// assignment and publishes nothing.
func (s *IncidentManagementService) SetRoleAssignment(ctx context.Context, incidentID uuid.UUID, roleID uuid.UUID, userID uuid.UUID) (*ent.IncidentRoleAssignment, error) {
	return ent.WithTxReturning(ctx, s.db, func(ctx context.Context, tx *ent.Client) (*ent.IncidentRoleAssignment, error) {
		// The incident row lock keeps concurrent assignments within the role's limit.
		lockIncident := tx.Incident.Query().
			Where(incident.ID(incidentID)).
			ForUpdate()
		inc, lockErr := lockIncident.Only(ctx)
		if lockErr != nil {
			return nil, fmt.Errorf("lock incident: %w", lockErr)
		}
		if inc.IsExternalResource() {
			return nil, errExternalIncident
		}
		role, roleErr := tx.IncidentRole.Get(ent.IncludeArchived(ctx), roleID)
		if roleErr != nil {
			return nil, fmt.Errorf("get incident role: %w", roleErr)
		}
		if role.ArchiveTime != nil {
			return nil, errs.New(errs.CodeInvalidInput, fmt.Sprintf("%s is archived.", role.Name))
		}

		queryExisting := tx.IncidentRoleAssignment.Query().
			Where(ira.IncidentID(incidentID), ira.RoleID(roleID), ira.UserID(userID)).
			WithRole().
			WithUser()
		existing, existingErr := queryExisting.Only(ctx)
		if existingErr != nil {
			if !ent.IsNotFound(existingErr) {
				return nil, fmt.Errorf("query role assignment: %w", existingErr)
			}
		} else {
			return existing, nil
		}

		if role.MaxAssignees != nil {
			queryHolders := tx.IncidentRoleAssignment.Query().
				Where(ira.IncidentID(incidentID), ira.RoleID(roleID))
			holders, countErr := queryHolders.Count(ctx)
			if countErr != nil {
				return nil, fmt.Errorf("count role assignments: %w", countErr)
			}
			if holders >= *role.MaxAssignees {
				people := "people"
				if *role.MaxAssignees == 1 {
					people = "person"
				}
				return nil, errs.New(errs.CodeConflict, fmt.Sprintf("%s can be held by %d %s in an incident.", role.Name, *role.MaxAssignees, people))
			}
		}

		create := tx.IncidentRoleAssignment.Create().
			SetIncidentID(incidentID).
			SetRoleID(roleID).
			SetUserID(userID)
		created, createErr := create.Save(ctx)
		if createErr != nil {
			return nil, fmt.Errorf("create role assignment: %w", createErr)
		}
		if publishErr := s.msgs.Publish(ctx, rez.EventOnIncidentUpdated{IncidentId: incidentID}); publishErr != nil {
			return nil, fmt.Errorf("publish incident update: %w", publishErr)
		}
		return tx.IncidentRoleAssignment.Query().
			Where(ira.ID(created.ID)).
			WithRole().
			WithUser().
			Only(ctx)
	})
}

func (s *IncidentManagementService) RemoveRoleAssignment(ctx context.Context, assignmentID uuid.UUID) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *ent.Client) error {
		assignment, queryErr := tx.IncidentRoleAssignment.Get(ctx, assignmentID)
		if queryErr != nil {
			return fmt.Errorf("get role assignment: %w", queryErr)
		}
		inc, incidentErr := tx.Incident.Get(ctx, assignment.IncidentID)
		if incidentErr != nil {
			return fmt.Errorf("get incident: %w", incidentErr)
		}
		if inc.IsExternalResource() {
			return errExternalIncident
		}
		if deleteErr := tx.IncidentRoleAssignment.DeleteOneID(assignmentID).Exec(ctx); deleteErr != nil {
			return fmt.Errorf("delete role assignment: %w", deleteErr)
		}
		if publishErr := s.msgs.Publish(ctx, rez.EventOnIncidentUpdated{IncidentId: assignment.IncidentID}); publishErr != nil {
			return fmt.Errorf("publish incident update: %w", publishErr)
		}
		return nil
	})
}
