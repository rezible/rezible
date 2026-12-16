package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/execution"
	"github.com/rezible/rezible/pkg/integrations"
)

// maxDeliveryBytes bounds a delivery body while it is read.
const maxDeliveryBytes = 5 << 20

// sourceInstallationEvent is the event GitHub sends when the app is installed, uninstalled or suspended.
const sourceInstallationEvent = "installation"

// endingInstallationActions are the installation event actions that end the app's access to the organization.
var endingInstallationActions = []string{"deleted", "suspend"}

type webhookHandler struct {
	secret        string
	provEvents    rez.ProviderEventPipelineService
	installations rez.IntegrationInstallationLookup
	remover       rez.IntegrationInstallationRemover
	jobs          rez.JobService
}

func newWebhookHandler(secret string, provEvents rez.ProviderEventPipelineService, installations rez.IntegrationInstallationLookup, remover rez.IntegrationInstallationRemover, js rez.JobService) http.Handler {
	return &webhookHandler{secret: secret, provEvents: provEvents, installations: installations, remover: remover, jobs: js}
}

func (h *webhookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDeliveryBytes))
	if readErr != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](readErr); tooLarge {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}
	if len(body) == 0 {
		http.Error(w, "empty body", http.StatusBadRequest)
		return
	}

	if !h.validateHMAC(body, r.Header.Get("X-Hub-Signature-256")) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	eventType := r.Header.Get("X-GitHub-Event")
	if eventType == "" {
		http.Error(w, "missing X-GitHub-Event header", http.StatusBadRequest)
		return
	}

	deliveryRef := r.Header.Get("X-GitHub-Delivery")

	var delivered deliveredInstallation
	if eventType == sourcePushEvent {
		var payload pushEventPayload
		if jsonErr := json.Unmarshal(body, &payload); jsonErr != nil {
			slog.Error("failed to unmarshal payload", "error", jsonErr.Error())
		}
		delivered = deliveredInstallation{AccountID: payload.Repository.Owner.ID, InstallationID: payload.Installation.ID}
	} else if eventType == sourceInstallationEvent {
		var payload installationEventPayload
		if jsonErr := json.Unmarshal(body, &payload); jsonErr != nil {
			http.Error(w, "invalid installation event", http.StatusBadRequest)
			return
		}
		code, endErr := h.endInstallation(r.Context(), payload)
		if endErr != nil {
			http.Error(w, endErr.Error(), code)
			return
		}
		w.WriteHeader(code)
		return
	} else if eventType == sourcePullEvent {
		var payload pullRequestPayload
		if jsonErr := json.Unmarshal(body, &payload); jsonErr != nil {
			slog.Error("failed to unmarshal payload", "error", jsonErr.Error())
		}
		if !slices.Contains(reconciledPullRequestActions, payload.Action) {
			w.WriteHeader(http.StatusOK)
			return
		}
		if payload.Number == 0 || payload.Repository.ID == 0 || payload.Repository.Owner.ID == 0 || payload.Installation.ID == 0 {
			http.Error(w, "missing github pull request identity", http.StatusBadRequest)
			return
		}
		code, scheduleErr := h.schedulePullRequestReconcile(r.Context(), payload, time.Now().UTC())
		if scheduleErr != nil {
			http.Error(w, scheduleErr.Error(), code)
			return
		}
		w.WriteHeader(code)
		return
	} else {
		w.WriteHeader(http.StatusOK)
		return
	}
	if deliveryRef == "" || delivered.AccountID == 0 || delivered.InstallationID == 0 {
		http.Error(w, "missing github event identity", http.StatusBadRequest)
		return
	}

	pe := rez.ProviderEvent{
		Provider:            ProviderName,
		ProviderNamespace:   strconv.FormatInt(delivered.AccountID, 10),
		ProviderEventSource: eventType,
		ProviderEventRef:    deliveryRef,
		Attributes:          body,
		ReceivedAt:          time.Now().UTC(),
	}

	code, ingestErr := h.ingestEvent(r.Context(), delivered, pe)
	if ingestErr != nil {
		http.Error(w, ingestErr.Error(), code)
		return
	}

	w.WriteHeader(code)
}

// deliveredInstallation is the GitHub organization and app installation a signed delivery came from.
type deliveredInstallation struct {
	AccountID      int64
	InstallationID int64
}

// lookupInstallation returns the installation of the delivery's organization, when it was set up with the GitHub app
// installation that sent the delivery. A delivery from any other GitHub installation of the organization finds none.
func (h *webhookHandler) lookupInstallation(ctx context.Context, delivered deliveredInstallation) (*ent.Integration, int, error) {
	lookup := rez.LookupInstallationParams{Name: integrationName, ProviderInstallationRef: strconv.FormatInt(delivered.AccountID, 10)}
	intg, lookupErr := h.installations.LookupInstallation(execution.NewSystemContext(ctx), lookup)
	if lookupErr != nil {
		if ent.IsNotFound(lookupErr) {
			return nil, http.StatusNotFound, fmt.Errorf("no installation for github account")
		}
		slog.ErrorContext(ctx, "failed to lookup github installation", "error", lookupErr)
		return nil, http.StatusInternalServerError, lookupErr
	}
	cfg, cfgErr := parseInstallationConfig(intg.InstallationConfig)
	if cfgErr != nil {
		slog.ErrorContext(ctx, "invalid github installation config", "error", cfgErr, "integration_id", intg.ID)
		return nil, http.StatusInternalServerError, fmt.Errorf("invalid github installation config")
	}
	if cfg.InstallationID != delivered.InstallationID {
		return nil, http.StatusNotFound, fmt.Errorf("no installation for github app installation")
	}
	return intg, http.StatusOK, nil
}

// endInstallation deletes the installation an uninstall or suspension of its GitHub app installation ends, unless
// it has been set up again since.
func (h *webhookHandler) endInstallation(ctx context.Context, payload installationEventPayload) (int, error) {
	if !slices.Contains(endingInstallationActions, payload.Action) {
		return http.StatusOK, nil
	}
	delivered := deliveredInstallation{AccountID: payload.Installation.Account.ID, InstallationID: payload.Installation.ID}
	if delivered.AccountID == 0 || delivered.InstallationID == 0 {
		return http.StatusBadRequest, fmt.Errorf("missing github installation identity")
	}
	intg, code, lookupErr := h.lookupInstallation(ctx, delivered)
	if lookupErr != nil {
		if code == http.StatusNotFound {
			return http.StatusOK, nil
		}
		return code, lookupErr
	}
	ctx = execution.NewTenantContext(ctx, intg.TenantID)
	if deleteErr := h.remover.DeleteInstallation(ctx, intg.ID, &intg.AuthorizationID); deleteErr != nil {
		slog.ErrorContext(ctx, "failed to delete ended github installation", "error", deleteErr, "integration_id", intg.ID)
		return http.StatusInternalServerError, deleteErr
	}
	return http.StatusOK, nil
}

// schedulePullRequestReconcile schedules fetching the pull request's state a debounce after receivedAt, under the
// installation's current authorization.
func (h *webhookHandler) schedulePullRequestReconcile(ctx context.Context, payload pullRequestPayload, receivedAt time.Time) (int, error) {
	delivered := deliveredInstallation{AccountID: payload.Repository.Owner.ID, InstallationID: payload.Installation.ID}
	intg, code, lookupErr := h.lookupInstallation(ctx, delivered)
	if lookupErr != nil {
		return code, lookupErr
	}
	ctx = execution.NewTenantContext(ctx, intg.TenantID)
	args := reconcilePullRequestArgs{
		Grant:                integrations.GrantRefOf(intg),
		GithubInstallationID: delivered.InstallationID,
		RepositoryID:         payload.Repository.ID,
		Number:               payload.Number,
		DeliveredAt:          receivedAt,
	}
	opts := args.InsertOpts()
	opts.ScheduledAt = receivedAt.Add(pullRequestDebounce)
	if _, insertErr := h.jobs.Insert(ctx, args, &opts); insertErr != nil {
		slog.ErrorContext(ctx, "failed to schedule github pull request reconcile", "error", insertErr)
		return http.StatusInternalServerError, insertErr
	}
	return http.StatusOK, nil
}

func (h *webhookHandler) ingestEvent(ctx context.Context, delivered deliveredInstallation, pe rez.ProviderEvent) (int, error) {
	intg, code, lookupErr := h.lookupInstallation(ctx, delivered)
	if lookupErr != nil {
		return code, lookupErr
	}

	ctx = execution.NewTenantContext(ctx, intg.TenantID)
	pe.IntegrationID = &intg.ID

	if ingestErr := h.provEvents.Ingest(ctx, pe); ingestErr != nil {
		slog.ErrorContext(ctx, "failed to ingest github webhook event", "error", ingestErr)
		return http.StatusInternalServerError, ingestErr
	}

	return http.StatusOK, nil
}

// webhookInstallation is the GitHub app installation that sent a delivery.
type webhookInstallation struct {
	ID int64 `json:"id"`
}

type installationEventPayload struct {
	Action       string `json:"action"`
	Installation struct {
		ID      int64 `json:"id"`
		Account struct {
			ID int64 `json:"id"`
		} `json:"account"`
	} `json:"installation"`
}

type pushEventPayload struct {
	Installation webhookInstallation `json:"installation"`
	After        string              `json:"after"`
	Repository   struct {
		FullName string `json:"full_name"`
		Owner    struct {
			ID int64 `json:"id"`
		} `json:"owner"`
	} `json:"repository"`
}

type pullRequestPayload struct {
	Installation webhookInstallation `json:"installation"`
	Action       string              `json:"action"`
	Number       int                 `json:"number"`
	Repository   struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
		Owner    struct {
			ID int64 `json:"id"`
		} `json:"owner"`
	} `json:"repository"`
}

func (h *webhookHandler) validateHMAC(body []byte, signature string) bool {
	sig := strings.TrimPrefix(signature, "sha256=")
	if len(sig) == 0 || len(h.secret) == 0 {
		return false
	}
	sigBytes, decodeErr := hex.DecodeString(sig)
	if decodeErr != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(h.secret))
	mac.Write(body)
	expected := mac.Sum(nil)
	if !hmac.Equal(sigBytes, expected) {
		slog.Debug("github webhook signature mismatch",
			"got", fmt.Sprintf("%x", sigBytes),
		)
		return false
	}
	return true
}
