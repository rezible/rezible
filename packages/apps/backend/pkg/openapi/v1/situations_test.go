package v1

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/incident"
)

func TestSituationLinkedIncidents(t *testing.T) {
	open := &ent.Incident{ID: uuid.New(), Number: 2, ResponseState: incident.ResponseStateMitigated}
	resolved := &ent.Incident{ID: uuid.New(), Number: 3, ResponseState: incident.ResponseStateResolved}
	s := &ent.Situation{ID: uuid.New(), Number: 1}
	s.Edges.Incidents = []*ent.Incident{open, resolved}
	converted := SituationSummaryFromRez(&rez.ListedSituation{Situation: s})
	require.Equal(t, []SituationIncident{
		{Id: open.ID, Reference: "INC-2", Resolved: false},
		{Id: resolved.ID, Reference: "INC-3", Resolved: true},
	}, converted.Attributes.LinkedIncidents)
}
