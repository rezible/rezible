package github

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/test"
	"github.com/rezible/rezible/test/mocks"
)

type WebhookHandlerSuite struct {
	test.Suite
}

func TestWebhookHandlerSuite(t *testing.T) {
	suite.Run(t, &WebhookHandlerSuite{Suite: test.NewSuite()})
}

func (s *WebhookHandlerSuite) TestOversizedDeliveryIsRejectedBeforeReadingInFull() {
	body := strings.NewReader(strings.Repeat(" ", 2*maxDeliveryBytes))
	request := httptest.NewRequest(http.MethodPost, "/", body)
	recorder := httptest.NewRecorder()

	newWebhookHandler("secret", nil, nil, nil, nil).ServeHTTP(recorder, request)

	s.Require().Equal(http.StatusRequestEntityTooLarge, recorder.Code)
	s.Require().Positive(body.Len(), "the handler read the whole body")
}

func (s *WebhookHandlerSuite) TestUninstallDeletesTheInstallationItEnds() {
	installations, intg := newStubInstallations(s.T())
	remover := mocks.NewMockIntegrationInstallationRemover(s.T())
	remover.EXPECT().
		DeleteInstallation(mock.Anything, intg.ID, &intg.AuthorizationID).
		Return(nil).
		Times(2)
	handler := newWebhookHandler("secret", nil, installations, remover, nil)
	deliver := func(action string, installationID int64) int {
		body := fmt.Sprintf(`{"action":%q,"installation":{"id":%d,"account":{"id":1001}}}`, action, installationID)
		return deliverWebhook(handler, sourceInstallationEvent, body)
	}

	s.Require().Equal(http.StatusOK, deliver("deleted", 5))
	s.Require().Equal(http.StatusOK, deliver("suspend", 5))
	s.Require().Equal(http.StatusOK, deliver("deleted", 6), "an earlier GitHub installation of the organization ends nothing")
	s.Require().Equal(http.StatusOK, deliver("unsuspend", 5))
}
