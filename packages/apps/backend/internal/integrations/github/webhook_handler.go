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
	in "github.com/rezible/rezible/ent/integration"
	"github.com/rezible/rezible/pkg/execution"
)

// maxDeliveryBytes bounds a delivery body while it is read.
const maxDeliveryBytes = 5 << 20

type webhookHandler struct {
	secret        string
	provEvents    rez.ProviderEventPipelineService
	installations rez.IntegrationInstallationLookup
	jobs          rez.JobService
}

func newWebhookHandler(secret string, provEvents rez.ProviderEventPipelineService, installations rez.IntegrationInstallationLookup, js rez.JobService) http.Handler {
	return &webhookHandler{secret: secret, provEvents: provEvents, installations: installations, jobs: js}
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

	providerNamespace := ""
	if eventType == sourcePushEvent {
		var payload pushEventPayload
		if jsonErr := json.Unmarshal(body, &payload); jsonErr != nil {
			slog.Error("failed to unmarshal payload", "error", jsonErr.Error())
		}
		providerNamespace = fmt.Sprintf("%d", payload.Repository.Owner.ID)
	} else if eventType == sourcePullEvent {
		var payload pullRequestPayload
		if jsonErr := json.Unmarshal(body, &payload); jsonErr != nil {
			slog.Error("failed to unmarshal payload", "error", jsonErr.Error())
		}
		if !slices.Contains(reconciledPullRequestActions, payload.Action) {
			w.WriteHeader(http.StatusOK)
			return
		}
		if payload.Number == 0 || payload.Repository.ID == 0 || payload.Repository.Owner.ID == 0 {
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
	if deliveryRef == "" || providerNamespace == "0" {
		http.Error(w, "missing github event identity", http.StatusBadRequest)
		return
	}

	pe := rez.ProviderEvent{
		Provider:            ProviderName,
		ProviderNamespace:   providerNamespace,
		ProviderEventSource: eventType,
		ProviderEventRef:    deliveryRef,
		Attributes:          body,
		ReceivedAt:          time.Now().UTC(),
	}

	code, ingestErr := h.ingestEvent(r.Context(), pe)
	if ingestErr != nil {
		http.Error(w, ingestErr.Error(), code)
		return
	}

	w.WriteHeader(code)
}

// lookupInstallation returns the installation of the GitHub account.
func (h *webhookHandler) lookupInstallation(ctx context.Context, accountID string) (*ent.Integration, int, error) {
	lookupInstallation := in.And(in.Name(integrationName), in.ProviderInstallationRef(accountID))
	intg, lookupErr := h.installations.LookupInstallation(execution.NewSystemContext(ctx), lookupInstallation)
	if lookupErr != nil {
		if ent.IsNotFound(lookupErr) {
			return nil, http.StatusNotFound, fmt.Errorf("no installation for github account")
		}
		slog.ErrorContext(ctx, "failed to lookup github installation", "error", lookupErr)
		return nil, http.StatusInternalServerError, lookupErr
	}
	return intg, http.StatusOK, nil
}

// schedulePullRequestReconcile schedules fetching the pull request's state a debounce after receivedAt.
func (h *webhookHandler) schedulePullRequestReconcile(ctx context.Context, payload pullRequestPayload, receivedAt time.Time) (int, error) {
	intg, code, lookupErr := h.lookupInstallation(ctx, strconv.FormatInt(payload.Repository.Owner.ID, 10))
	if lookupErr != nil {
		return code, lookupErr
	}
	ctx = execution.NewTenantContext(ctx, intg.TenantID)
	args := reconcilePullRequestArgs{
		IntegrationID: intg.ID,
		RepositoryID:  payload.Repository.ID,
		Number:        payload.Number,
		DeliveredAt:   receivedAt,
	}
	opts := args.InsertOpts()
	opts.ScheduledAt = receivedAt.Add(pullRequestDebounce)
	if _, insertErr := h.jobs.Insert(ctx, args, &opts); insertErr != nil {
		slog.ErrorContext(ctx, "failed to schedule github pull request reconcile", "error", insertErr)
		return http.StatusInternalServerError, insertErr
	}
	return http.StatusOK, nil
}

func (h *webhookHandler) ingestEvent(ctx context.Context, pe rez.ProviderEvent) (int, error) {
	intg, code, lookupErr := h.lookupInstallation(ctx, pe.ProviderNamespace)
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

type pushEventPayload struct {
	After      string `json:"after"`
	Repository struct {
		FullName string `json:"full_name"`
		Owner    struct {
			ID int64 `json:"id"`
		} `json:"owner"`
	} `json:"repository"`
}

type pullRequestPayload struct {
	Action     string `json:"action"`
	Number     int    `json:"number"`
	Repository struct {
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
