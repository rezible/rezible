// Package errs separates what a caller may see of an error from its cause.
package errs

import (
	"errors"
	"fmt"
	"slices"

	"go.opentelemetry.io/otel/attribute"
)

type Code string

const (
	CodeInvalidInput    Code = "invalid_input"
	CodeUnprocessable   Code = "unprocessable"
	CodeUnauthenticated Code = "unauthenticated"
	CodeForbidden       Code = "forbidden"
	CodeNotFound        Code = "not_found"
	CodeConflict        Code = "conflict"
	CodeRateLimited     Code = "rate_limited"
	CodeUnavailable     Code = "unavailable"
	CodeNotImplemented  Code = "not_implemented"
	CodeInternal        Code = "internal"
)

var defaultMessages = map[Code]string{
	CodeInvalidInput:    "Some of the details are invalid.",
	CodeUnprocessable:   "The request can't be completed as sent.",
	CodeUnauthenticated: "Sign in to continue.",
	CodeForbidden:       "You don't have permission to do this.",
	CodeNotFound:        "It doesn't exist or was removed.",
	CodeConflict:        "It conflicts with something that already exists.",
	CodeRateLimited:     "Too many requests. Try again shortly.",
	CodeUnavailable:     "Temporarily unavailable. Try again shortly.",
	CodeNotImplemented:  "Not available yet.",
	CodeInternal:        "Something went wrong.",
}

// Codes returns every code, sorted.
func Codes() []Code {
	codes := make([]Code, 0, len(defaultMessages))
	for code := range defaultMessages {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	return codes
}

// Sentinels for failures callers tell apart with errors.Is.
var (
	ErrTenantContextMissing = Wrap(errors.New("tenant access context not set"), CodeInternal, "")
	ErrForbidden            = New(CodeForbidden, "")
	ErrAuthSessionMissing   = Wrap(errors.New("auth session missing"), CodeUnauthenticated, "")
	ErrAuthSessionExpired   = Wrap(errors.New("auth session expired"), CodeUnauthenticated, "")
	ErrAuthSessionInvalid   = Wrap(errors.New("auth session invalid"), CodeUnauthenticated, "")
	ErrConflict             = New(CodeConflict, "")
	ErrInvalidInput         = New(CodeInvalidInput, "")
	ErrUnprocessableInput   = New(CodeUnprocessable, "")
	ErrNotFound             = New(CodeNotFound, "")
	ErrNotImplemented       = New(CodeNotImplemented, "")
	ErrRateLimited          = New(CodeRateLimited, "")
	// ErrAgentSessionBusy is a turn requested while another turn of the session is active. The same request can
	// succeed when retried later.
	ErrAgentSessionBusy = Wrap(fmt.Errorf("agent session is busy: %w", ErrConflict), CodeConflict, "")
	// ErrAgentSessionPruned is a turn requested for a session whose transcript retention removed. Later turns
	// replay earlier messages, so the session can never continue.
	ErrAgentSessionPruned = Wrap(fmt.Errorf("agent session transcript was pruned: %w", ErrConflict), CodeConflict,
		"This conversation's history was removed 90 days after its last update, so it can't continue.")
	// ErrAgentTokenBudgetUsed is agent work refused because the organization's agent turns used its monthly
	// token budget. Its public text names the budget as the product does, the investigation budget. It is a
	// conflict so the frontend shows its text.
	ErrAgentTokenBudgetUsed = Wrap(fmt.Errorf("agent token budget used: %w", ErrConflict), CodeConflict,
		"This organization has used its investigation budget for this month. It resets on the 1st at 00:00 UTC.")
	// ErrAgentClassTokenBudgetUsed is a non-reactive agent's work refused because its agent used its own monthly
	// share of the organization's token budget. Investigations and chat keep the rest.
	ErrAgentClassTokenBudgetUsed = Wrap(fmt.Errorf("agent class token budget used: %w", ErrConflict), CodeConflict,
		"This organization has used this month's budget for this kind of agent work. Investigations are not affected. It resets on the 1st at 00:00 UTC.")
	// ErrAgentTurnBudgetUsed is a model call or provider read refused because the turn used its own budget,
	// counted across its attempts. Another attempt is refused the same way.
	ErrAgentTurnBudgetUsed = Wrap(fmt.Errorf("agent turn budget used: %w", ErrConflict), CodeConflict,
		"This turn used its budget of model tokens and provider reads.")
	// ErrAgentTurnAttemptEnded is a write by an attempt that no longer holds its turn's claim: the turn was
	// aborted, finished, deleted with its session or claimed by a replacement attempt.
	ErrAgentTurnAttemptEnded = Wrap(fmt.Errorf("agent turn attempt ended: %w", ErrConflict), CodeConflict, "")
	// ErrAgentSessionDeleted is a turn requested, retried or claimed for a deleted session.
	ErrAgentSessionDeleted = Wrap(fmt.Errorf("agent session was deleted: %w", ErrNotFound), CodeNotFound, "")
	// ErrAgentUserLimitReached is on-demand agent work refused because the member reached their own limit of
	// runs at once or per day, so one member cannot use the organization's share. Callers wrap it with the
	// limit's text.
	ErrAgentUserLimitReached = Wrap(fmt.Errorf("agent user limit reached: %w", ErrRateLimited), CodeRateLimited, "")
	// ErrKnowledgeSubjectMerged is a knowledge entity or relationship whose aliases an entity merge moved while
	// the caller waited for its locks: a re-read under the locks finds them on a subject it did not lock, or finds a
	// subject it touched redirected. Work retried against the merged graph finds the survivor.
	ErrKnowledgeSubjectMerged = Wrap(fmt.Errorf("knowledge subject was merged into another: %w", ErrConflict), CodeConflict, "")
)

type Error struct {
	Code   Code
	Public string               // safe for a caller to see; empty means the code's default text
	Attrs  []attribute.KeyValue // added to the boundary's log line and span
	Err    error                // the cause; never shown to a caller
}

// Error is for logs: the public text (or the code), then the cause.
func (e *Error) Error() string {
	text := e.Public
	if text == "" {
		text = string(e.Code)
	}
	if e.Err != nil {
		return text + ": " + e.Err.Error()
	}
	return text
}

func (e *Error) Unwrap() error {
	return e.Err
}

func New(code Code, public string, attrs ...attribute.KeyValue) *Error {
	return &Error{Code: code, Public: public, Attrs: attrs}
}

func Wrap(cause error, code Code, public string, attrs ...attribute.KeyValue) *Error {
	return &Error{Code: code, Public: public, Attrs: attrs, Err: cause}
}

// CodeOf returns the code of the outermost *Error in the chain, or CodeInternal if there is none.
func CodeOf(cause error) Code {
	if e, ok := errors.AsType[*Error](cause); ok {
		return e.Code
	}
	return CodeInternal
}

// PublicMessage returns the public text of the outermost *Error in the chain, or its code's default text.
func PublicMessage(cause error) string {
	e, ok := errors.AsType[*Error](cause)
	if !ok {
		return defaultMessages[CodeInternal]
	}
	if e.Public != "" {
		return e.Public
	}
	if text, known := defaultMessages[e.Code]; known {
		return text
	}
	return defaultMessages[CodeInternal]
}
