package v1

import (
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/pkg/errs"
)

func TestUnfinishedOperations(t *testing.T) {
	sessionPath := VersionPrefix + "/ai/agent_sessions/" + uuid.NewString()
	unfinishedPath := VersionPrefix + ListTeams.Path
	retryPath := VersionPrefix + "/ai/agent_turns/" + uuid.NewString() + "/retry"
	// Security rejects every request, so a request that is not gated answers 401.
	handler := securedHandler{security: failingSecurity{rejectErr: errs.ErrAuthSessionMissing}}

	t.Run("not found by default", func(t *testing.T) {
		api := humatest.Wrap(t, MakeApi(handler, false))

		for _, tc := range []struct {
			name    string
			method  string
			path    string
			headers []any
		}{
			{"list-teams", http.MethodGet, unfinishedPath, nil},
			{"create-agent-session", http.MethodPost, VersionPrefix + CreateAgentSession.Path, nil},
			{"request-agent-turn", http.MethodPost, sessionPath + "/turns", nil},
			{"stream-agent-session-events", http.MethodGet, sessionPath + "/events", []any{"Accept: text/event-stream"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				response := api.Do(tc.method, tc.path, tc.headers...)

				require.Equal(t, http.StatusNotFound, response.Code)
				require.Equal(t, errs.CodeNotFound, decodeErrorResponse(t, response).Code)
			})
		}
		require.Equal(t, http.StatusUnauthorized, api.Post(retryPath).Code)
	})

	t.Run("served when enabled", func(t *testing.T) {
		api := humatest.Wrap(t, MakeApi(handler, true))

		require.Equal(t, http.StatusUnauthorized, api.Get(unfinishedPath).Code)
	})
}
