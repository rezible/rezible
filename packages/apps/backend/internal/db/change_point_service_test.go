package db

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	cp "github.com/rezible/rezible/ent/changepoint"
	dcd "github.com/rezible/rezible/ent/deploymentchangedetails"
	kne "github.com/rezible/rezible/ent/knowledgeentity"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/projections"
	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type ChangePointServiceSuite struct {
	dbTestSuite
}

func TestChangePointServiceSuite(t *testing.T) {
	suite.Run(t, &ChangePointServiceSuite{dbTestSuite: dbTestSuite{Suite: test.NewSuite()}})
}

// changePointServiceFixture holds the database the ChangePointServiceSuite tests use, and a change point service
// whose published messages are not asserted.
type changePointServiceFixture struct {
	s       *ChangePointServiceSuite
	tdb     rez.Database
	service *ChangePointService
}

func (s *ChangePointServiceSuite) newChangePointServiceFixture(ctx context.Context, tdb rez.Database) *changePointServiceFixture {
	msgs := mocks.NewMockMessageQueue(s.T())
	msgs.EXPECT().
		Publish(mock.Anything, mock.Anything).
		Return(nil).
		Maybe()
	jobService := mocks.NewMockJobService(s.T())
	jobService.EXPECT().
		InsertMany(mock.Anything, mock.Anything).
		Return(nil, nil).
		Maybe()
	service, serviceErr := NewChangePointService(tdb, msgs, jobService, NewChangeProposalService(tdb, test.NewClock(time.Now()), jobService))
	s.Require().NoError(serviceErr)
	return &changePointServiceFixture{s: s, tdb: tdb, service: service}
}

// deploymentAttributes completes the attributes with the fields every deployment event has: an external ID and
// a watched production environment, the service unless subjectless, and the started status when they state
// none.
func (f *changePointServiceFixture) deploymentAttributes(ctx context.Context, attributes string, subjectless bool) string {
	var fields map[string]any
	f.s.Require().NoError(json.Unmarshal([]byte(attributes), &fields))
	fields["external_id"] = "run-1"
	fields["environment_scope"] = map[string]any{
		"resolved": map[string]any{"environment_id": f.s.ProductionEnvironmentID(ctx, f.tdb), "watch_mode": "watched"},
	}
	if !subjectless {
		fields["service"] = map[string]any{
			"ref":          map[string]any{"provider": "test", "provider_namespace": "tests", "resource_ref": "checkout"},
			"category":     kne.CategoryContainer,
			"kind":         "service",
			"display_name": "checkout",
		}
	}
	if _, stated := fields["status"]; !stated {
		fields["status"] = projections.DeploymentStatusStarted
	}
	encoded, encodeErr := json.Marshal(fields)
	f.s.Require().NoError(encodeErr)
	return string(encoded)
}

func (s *ChangePointServiceSuite) TestRecordDeploymentInvolvement() {
	at := time.Date(2026, 10, 7, 14, 0, 0, 0, time.UTC)
	for name, reverse := range map[string]bool{"started first": false, "succeeded first": true} {
		s.Run(name, func() {
			ctx, tdb := s.SetupTestDatabase()
			f := s.newChangePointServiceFixture(ctx, tdb)
			graph := s.newKnowledgeGraphFixture(ctx, tdb)
			checkout := graph.entity(kne.CategoryContainer, "service", "test", "checkout")
			repository := graph.entity(kne.CategoryCode, "repository", "test", "acme/checkout")
			involvement := func(ref rez.KnowledgeEntityRef, assertion string) rez.KnowledgeEvidenceRef {
				evidence := graph.observeEntity(ref, ref.ProviderResourceRef.ResourceRef)
				evidence.Assertion = assertion
				return evidence
			}
			deployment := func(offset time.Duration, attributes string, evidence ...rez.KnowledgeEvidenceRef) *ent.NormalizedEvent {
				return graph.changePointEvent(ctx, "deployment:run-1", projections.KindDeployment, at.Add(offset), f.deploymentAttributes(ctx, attributes, len(evidence) == 0), evidence...)
			}
			record := func(event *ent.NormalizedEvent) {
				params := rez.RecordDeploymentParams{
					Event: event,
					// Each event's evidence is ingested as it is created.
					IngestEvidence: func(context.Context, *ent.NormalizedEvent) error { return nil },
				}
				s.Require().NoError(f.service.RecordDeployment(ctx, params))
			}
			involved := func() []*ent.ChangePointInvolvement {
				rows, rowsErr := tdb.Client(ctx).ChangePointInvolvement.Query().All(ctx)
				s.Require().NoError(rowsErr)
				return rows
			}
			started := deployment(0, `{"status":"started","version":"old"}`,
				involvement(checkout, projections.AssertionDeploymentService), involvement(repository, projections.AssertionDeploymentRepository))
			succeeded := deployment(time.Minute, `{"status":"succeeded"}`, involvement(checkout, projections.AssertionDeploymentService))
			events := []*ent.NormalizedEvent{started, succeeded}
			if reverse {
				slices.Reverse(events)
			}
			for _, event := range events {
				record(event)
			}

			point, queryErr := tdb.Client(ctx).ChangePoint.Query().WithDeploymentDetails().Only(ctx)
			s.Require().NoError(queryErr)
			s.Equal(succeeded.ID, point.LatestEventID)
			s.True(succeeded.OccurredAt.Equal(point.OccurredAt))
			s.True(started.ReceivedAt.Equal(point.FirstObservedAt), "first observed when the earliest phase was received")
			s.Equal(graph.entityID(ctx, repository), *point.Edges.DeploymentDetails.RepoEntityID, "the repository only the start names")
			rows := involved()
			s.Require().Len(rows, 1, "the deployed service, and not the repository, is involved")
			s.Equal(projections.RoleChangedSubject, rows[0].Role)
			evidence, evidenceErr := tdb.Client(ctx).KnowledgeEvidence.Get(ctx, rows[0].EvidenceID)
			s.Require().NoError(evidenceErr)
			s.Equal(succeeded.ID, evidence.EventID, "the highest ranked phase naming the service is cited")

			for _, event := range []*ent.NormalizedEvent{started, succeeded} {
				record(event)
				after, getErr := tdb.Client(ctx).ChangePoint.Query().Where(cp.ID(point.ID)).WithDeploymentDetails().Only(ctx)
				s.Require().NoError(getErr)
				s.True(point.UpdatedAt.Equal(after.UpdatedAt), "reprocessing changes nothing")
				s.True(point.Edges.DeploymentDetails.UpdatedAt.Equal(after.Edges.DeploymentDetails.UpdatedAt))
				s.Equal(rows[0].ID, involved()[0].ID, "the involvement rows are unchanged")
			}

			// A later failure reporting only its status ranks highest, and keeps the service evidence.
			failed := deployment(2*time.Minute, `{"status":"failed"}`)
			record(failed)
			after, getErr := tdb.Client(ctx).ChangePoint.Query().Where(cp.ID(point.ID)).WithDeploymentDetails().Only(ctx)
			s.Require().NoError(getErr)
			s.Equal(failed.ID, after.LatestEventID)
			s.Equal(dcd.RolloutStatusFailed, after.Edges.DeploymentDetails.RolloutStatus)
			s.Equal(rows[0].ID, involved()[0].ID, "the subjectless phase keeps the service evidence")
		})
	}
}

func (s *ChangePointServiceSuite) TestListChangePoints() {
	ctx, tdb := s.SetupTestDatabase()
	f := s.newChangePointServiceFixture(ctx, tdb)
	graph := s.newKnowledgeGraphFixture(ctx, tdb)
	at := time.Date(2026, 10, 7, 14, 0, 0, 0, time.UTC)
	checkout := graph.entity(kne.CategoryContainer, "service", "test", "checkout")
	checkoutOtherAlias := checkout
	checkout.LinkingAttributes = testEntityLinkingAttributes{"service.name": "checkout"}
	checkoutOtherAlias.LinkingAttributes = checkout.LinkingAttributes
	checkoutOtherAlias.ProviderResourceRef.ResourceRef = "checkout-other"
	search := graph.entity(kne.CategoryContainer, "service", "test", "search")
	deployed := func(ref rez.KnowledgeEntityRef) rez.KnowledgeEvidenceRef {
		evidence := graph.observeEntity(ref, ref.ProviderResourceRef.ResourceRef)
		evidence.Assertion = projections.AssertionDeploymentService
		return evidence
	}
	record := func(ref string, offset time.Duration, status string, evidence ...rez.KnowledgeEvidenceRef) *ent.ChangePoint {
		attributes := f.deploymentAttributes(ctx, `{"status":"`+status+`"}`, false)
		event := graph.changePointEvent(ctx, ref, projections.KindDeployment, at.Add(offset), attributes, evidence...)
		params := rez.RecordDeploymentParams{
			Event:          event,
			IngestEvidence: func(context.Context, *ent.NormalizedEvent) error { return nil },
		}
		s.Require().NoError(f.service.RecordDeployment(ctx, params))
		point, pointErr := tdb.Client(ctx).ChangePoint.Query().Where(cp.ProviderResourceRef(ref)).Only(ctx)
		s.Require().NoError(pointErr)
		return point
	}
	first := record("first", 0, projections.DeploymentStatusSucceeded, deployed(checkout), deployed(checkoutOtherAlias))
	second := record("second", time.Minute, projections.DeploymentStatusFailed, deployed(checkout))
	third := record("third", time.Minute, projections.DeploymentStatusSucceeded, deployed(checkout))
	record("replaced", 0, projections.DeploymentStatusStarted, deployed(checkout))
	record("replaced", 2*time.Minute, projections.DeploymentStatusSucceeded, deployed(search))
	params := rez.ListChangePointsParams{EntityID: graph.entityID(ctx, checkout), Kind: projections.KindDeployment, Limit: 20}
	list := func(params rez.ListChangePointsParams) *rez.ChangePoints {
		points, listErr := f.service.ListChangePoints(ctx, params)
		s.Require().NoError(listErr)
		return points
	}
	ids := func(points *rez.ChangePoints) []uuid.UUID {
		result := make([]uuid.UUID, 0, len(points.ChangePoints))
		for _, point := range points.ChangePoints {
			result = append(result, point.ChangePoint.ID)
		}
		return result
	}
	tied := []uuid.UUID{second.ID, third.ID}
	slices.SortFunc(tied, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	all := list(params)
	s.Equal(append(tied, first.ID), ids(all), "latest involvement only, no duplicate for multiple aliases")
	for _, point := range all.ChangePoints {
		s.Require().NotNil(point.Involvement)
		s.Equal(params.EntityID, *point.Involvement.Edges.SubjectAlias.EntityID)
		if point.ChangePoint.ID == first.ID {
			s.Len(point.Involved, 2)
			lowest := slices.MinFunc(point.Involved, func(a, b *ent.ChangePointInvolvement) int {
				return strings.Compare(a.EvidenceID.String(), b.EvidenceID.String())
			})
			s.Equal(lowest.EvidenceID, point.Involvement.EvidenceID, "lowest evidence ID wins")
		}
	}
	createMerged := tdb.Client(ctx).KnowledgeEntity.Create().
		SetCategory(kne.CategoryContainer).
		SetKind("service").
		SetMergedIntoID(params.EntityID)
	merged := createMerged.SaveX(ctx)
	byMerged := params
	byMerged.EntityID = merged.ID
	s.Equal(ids(all), ids(list(byMerged)), "an entity merged into checkout lists checkout's change points")
	params.Limit = 2
	limited := list(params)
	s.True(limited.Cut)
	s.Equal(tied, ids(limited))
	params.Limit = 3
	s.False(list(params).Cut)
	params.Limit = 20
	for _, fromInclusive := range []bool{false, true} {
		for _, toInclusive := range []bool{false, true} {
			bounded := params
			bounded.From, bounded.To = at, at.Add(time.Minute)
			bounded.FromInclusive, bounded.ToInclusive = fromInclusive, toInclusive
			expected := []uuid.UUID{}
			if toInclusive {
				expected = append(expected, tied...)
			}
			if fromInclusive {
				expected = append(expected, first.ID)
			}
			s.Equal(expected, ids(list(bounded)))
		}
	}
	emptyBuckets := params
	emptyBuckets.RankedSegments = []rez.SegmentSelection{{}, {}}
	s.Empty(list(emptyBuckets).ChangePoints, "empty ranked buckets select nothing")
	ranked := params
	ranked.RankedSegments = []rez.SegmentSelection{{IDs: []uuid.UUID{uuid.New()}}, {NoSegment: true}}
	s.Equal(ids(all), ids(list(ranked)), "change points stating no segment match the later bucket")
	otherCtx, _ := s.SetupTestDatabase()
	other, otherErr := f.service.ListChangePoints(otherCtx, params)
	s.Require().NoError(otherErr)
	s.Empty(other.ChangePoints, "another tenant lists none")

	for _, invalid := range []rez.ListChangePointsParams{
		{Kind: projections.KindDeployment, EntityID: params.EntityID},
		{Kind: projections.KindDeployment, EntityID: params.EntityID, Limit: 101},
		{EntityID: params.EntityID, Limit: 1},
		{Kind: projections.KindCodeChange, EntityID: params.EntityID, Limit: 1},
		{Kind: projections.KindDeployment, EntityID: params.EntityID, Limit: 1,
			Roles: []string{projections.AssertionChangeRepository}},
	} {
		_, invalidErr := f.service.ListChangePoints(ctx, invalid)
		s.ErrorIs(invalidErr, errs.ErrInvalidInput)
	}
}
