package github

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/test/mocks"
)

func TestOversizedDeliveryIsRejectedBeforeReadingInFull(t *testing.T) {
	body := strings.NewReader(strings.Repeat(" ", 2*maxDeliveryBytes))
	request := httptest.NewRequest(http.MethodPost, "/", body)
	recorder := httptest.NewRecorder()

	newWebhookHandler("secret", nil, nil, nil, nil).ServeHTTP(recorder, request)

	require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code)
	require.Positive(t, body.Len(), "the handler read the whole body")
}

func TestUninstallDeletesTheInstallationItEnds(t *testing.T) {
	installations := newStubInstallations(t)
	remover := mocks.NewMockIntegrationInstallationRemover(t)
	remover.EXPECT().
		DeleteInstallation(mock.Anything, installations.intg.ID, &installations.intg.AuthorizationID).
		Return(nil).
		Times(2)
	handler := newWebhookHandler("secret", nil, installations, remover, nil)
	deliver := func(action string, installationID int64) int {
		body := fmt.Sprintf(`{"action":%q,"installation":{"id":%d,"account":{"id":1001}}}`, action, installationID)
		return deliverWebhook(handler, sourceInstallationEvent, body)
	}

	require.Equal(t, http.StatusOK, deliver("deleted", 5))
	require.Equal(t, http.StatusOK, deliver("suspend", 5))
	require.Equal(t, http.StatusOK, deliver("deleted", 6), "an earlier GitHub installation of the organization ends nothing")
	require.Equal(t, http.StatusOK, deliver("unsuspend", 5))
}
