package apiv1

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/internal/db"
	"github.com/rezible/rezible/pkg/errs"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
	"github.com/rezible/rezible/test"
)

type DiscussionHandlerSuite struct {
	test.Suite
}

func TestDiscussionHandlerSuite(t *testing.T) {
	suite.Run(t, &DiscussionHandlerSuite{Suite: test.NewSuite()})
}

func (s *DiscussionHandlerSuite) TestUnsupportedWritesAreNotImplemented() {
	_, tdb := s.SetupTestDatabase()
	ctx, identity := s.NewIdentity(tdb, "a")
	client := tdb.Client(ctx)
	analysis := client.SystemAnalysis.Create().SaveX(ctx)
	thread := client.DiscussionThread.Create().
		SetUserID(identity.Session.UserID).
		SetAnalysis(analysis).
		SaveX(ctx)
	comment := client.DiscussionComment.Create().
		SetThread(thread).
		SetUserID(identity.Session.UserID).
		SetContent("original").
		SaveX(ctx)

	api := newUserAPI(s.T(), identity.Session)
	handler := newDiscussionHandler(db.NewDiscussionService(tdb))
	huma.Register(api, oapi.CreateDiscussionThread, handler.CreateDiscussionThread)
	huma.Register(api, oapi.CreateDiscussionComment, handler.CreateDiscussionComment)
	huma.Register(api, oapi.UpdateDiscussionComment, handler.UpdateDiscussionComment)
	huma.Register(api, oapi.GetDiscussionComment, handler.GetDiscussionComment)

	threadsPath := "/discussion-threads"
	commentsPath := threadsPath + "/" + thread.ID.String() + "/comments"
	commentPath := "/discussion-comments/" + comment.ID.String()
	requireNotImplemented := func(name string, code int, body []byte) {
		s.Require().Equal(http.StatusNotImplemented, code, "%s: %s", name, body)
		var decoded struct {
			Code errs.Code `json:"code"`
		}
		s.Require().NoError(json.Unmarshal(body, &decoded), name)
		s.Require().Equal(errs.CodeNotImplemented, decoded.Code, name)
	}

	createThread := api.Post(threadsPath, map[string]any{"attributes": map[string]any{
		"analysisId":     analysis.ID,
		"initialMessage": "why did this happen?",
	}})
	requireNotImplemented("create thread", createThread.Code, createThread.Body.Bytes())

	createComment := api.Post(commentsPath, map[string]any{"attributes": map[string]any{"content": "reply"}})
	requireNotImplemented("create comment", createComment.Code, createComment.Body.Bytes())

	updateComment := api.Patch(commentPath, map[string]any{"attributes": map[string]any{"content": "edited"}})
	requireNotImplemented("update comment", updateComment.Code, updateComment.Body.Bytes())

	s.Equal(1, client.DiscussionThread.Query().CountX(ctx))
	s.Equal(1, client.DiscussionComment.Query().CountX(ctx))
	s.Equal("original", client.DiscussionComment.GetX(ctx, comment.ID).Content)

	reply := api.Post(commentsPath, map[string]any{"attributes": map[string]any{
		"content":  "reply",
		"parentId": comment.ID,
	}})
	s.Equal(http.StatusBadRequest, reply.Code, reply.Body.String())

	read := api.Get(commentPath)
	s.Require().Equal(http.StatusOK, read.Code, read.Body.String())
	s.Contains(read.Body.String(), `"content":"original"`)
}
