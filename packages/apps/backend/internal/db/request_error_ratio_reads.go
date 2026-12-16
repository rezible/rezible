package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/providerread"
	"github.com/rezible/rezible/ent/schema/schematypes"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/integrations"
)

// requestErrorRatioReads finds and verifies the installations that read request error ratios, for every service
// that measures one. Each caller applies its own eligibility and zero-traffic rules to the verification.
type requestErrorRatioReads struct {
	integrations rez.InstalledIntegrationGetter
}

// reader is the installation's metric reader, when it has a datasource to read request metrics from now.
func (r requestErrorRatioReads) reader(ctx context.Context, integrationID uuid.UUID) (integrations.WatchMetricReader, error) {
	reader, lookupErr := integrations.LookupInstallationAs[integrations.WatchMetricReader](ctx, r.integrations, integrationID)
	if errors.Is(lookupErr, errs.ErrNotFound) {
		return nil, errs.Wrap(lookupErr, errs.CodeInvalidInput, "The metrics installation was removed. Choose another.")
	}
	if lookupErr != nil {
		return nil, errs.Wrap(lookupErr, errs.CodeInvalidInput, "The installation cannot read request metrics.")
	}
	if _, datasourceErr := reader.WatchDatasource(); datasourceErr != nil {
		return nil, errs.Wrap(datasourceErr, errs.CodeInvalidInput, "The installation has no metrics data source.")
	}
	return reader, nil
}

// verify checks the counter definition against the installation's current datasource over the verification window
// before at. The verification's result names the datasource it checked, the series and counts it observed, and a
// safe failure, beside a redacted sample of the series; an error is an installation that cannot read or a request
// that could not be made.
func (r requestErrorRatioReads) verify(ctx context.Context, integrationID uuid.UUID, definition schematypes.RequestErrorRatioRead, at time.Time) (*integrations.WatchMetricVerification, error) {
	reader, readerErr := r.reader(ctx, integrationID)
	if readerErr != nil {
		return nil, readerErr
	}
	params := integrations.WatchMetricVerifyParams{
		Definition: definition,
		End:        at,
	}
	verification, verifyErr := reader.VerifyWatchMetric(ctx, params)
	if verifyErr != nil {
		return nil, fmt.Errorf("verify request error ratio: %w", verifyErr)
	}
	if verification.ReadErr != nil {
		slog.WarnContext(ctx, "request error ratio verification read failed",
			"integration_id", integrationID, "error", verification.ReadErr)
	}
	return verification, nil
}

// requestErrorRatioReadRecord is the queries a request error ratio range read sent.
type requestErrorRatioReadRecord struct {
	Requests *integrations.ReadRecord `json:"requests,omitempty"`
	Errors   *integrations.ReadRecord `json:"errors,omitempty"`
}

// evidence is the queries the read sent, with their explore links, as a watch shows them.
func (r requestErrorRatioReadRecord) evidence() rez.WatchReadEvidence {
	query := func(record *integrations.ReadRecord) *rez.WatchReadQuery {
		if record == nil {
			return nil
		}
		return &rez.WatchReadQuery{Query: record.Query, ExploreURL: record.ExploreURL}
	}
	return rez.WatchReadEvidence{Requests: query(r.Requests), Errors: query(r.Errors)}
}

// queries counts the provider queries the read sent.
func (r requestErrorRatioReadRecord) queries() int {
	sent := 0
	if r.Requests != nil {
		sent++
	}
	if r.Errors != nil {
		sent++
	}
	return sent
}

// requestErrorRatioProviderRead is one range read of a request error ratio that a service made for itself, recorded
// as a session-less provider read: no agent session or turn makes or is charged for it.
type requestErrorRatioProviderRead struct {
	// tool names the operation that read, and input is what it asked for, in its own terms.
	tool            string
	input           any
	subjectEntityID *uuid.UUID
	integrationID   uuid.UUID
	// result is what the reader returned; failed is a read that returned an error, whose safe reason is
	// result.FailureReason.
	result *integrations.WatchBucketReadResult
	failed bool
	// finishedAt is when the provider read returned.
	finishedAt time.Time
}

// create records the read with the queries it sent and returns its ID.
func (r requestErrorRatioProviderRead) create(ctx context.Context, tx *ent.Client) (uuid.UUID, error) {
	input, inputErr := json.Marshal(r.input)
	if inputErr != nil {
		return uuid.Nil, fmt.Errorf("encode provider read input: %w", inputErr)
	}
	record, recordErr := json.Marshal(requestErrorRatioReadRecord{Requests: r.result.RequestRead, Errors: r.result.ErrorRead})
	if recordErr != nil {
		return uuid.Nil, fmt.Errorf("encode provider read: %w", recordErr)
	}
	createRead := tx.ProviderRead.Create().
		SetToolName(r.tool).
		SetNillableSubjectEntityID(r.subjectEntityID).
		SetIntegrationID(r.integrationID).
		SetInput(input).
		SetRead(record).
		SetFinishedAt(r.finishedAt)
	if r.failed {
		createRead.SetStatus(providerread.StatusFailed).
			SetError(string(r.result.FailureReason))
	} else {
		createRead.SetStatus(providerread.StatusSucceeded)
	}
	created, createErr := createRead.Save(ctx)
	if createErr != nil {
		return uuid.Nil, fmt.Errorf("create provider read: %w", createErr)
	}
	return created.ID, nil
}
