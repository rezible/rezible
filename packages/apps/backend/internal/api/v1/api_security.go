package apiv1

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/ent/user"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	oapi "github.com/rezible/rezible/pkg/openapi/v1"
)

type SecurityProvider struct {
	sessions rez.AuthSessionService
	cookie   rez.AppAuthSessionCookie
}

func NewRequestSecurityProvider(sess rez.AuthSessionService, cookie rez.AppAuthSessionCookie) *SecurityProvider {
	return &SecurityProvider{sessions: sess, cookie: cookie}
}

func DevelopmentAuthSession() *rez.UserAuthProviderSession {
	return &rez.UserAuthProviderSession{
		User: ent.User{
			Email:          "test@dev.rezible.com",
			Name:           "Dev User",
			AuthProviderID: "dev-user",
		},
		Org: ent.Organization{
			Name:           "Dev Org",
			AuthProviderID: "dev-org",
		},
		Role:      user.RoleAdmin,
		ExpiresAt: time.Now().Add(time.Hour),
	}
}

func (v *SecurityProvider) CreateRequestSecurityContext(w http.ResponseWriter, r *http.Request) (context.Context, error) {
	ctx, sessErr := v.createRequestSecurityContext(r)
	// A rejected cookie can never succeed again, so clear it rather than have the browser keep sending it.
	if errors.Is(sessErr, errs.ErrAuthSessionExpired) || errors.Is(sessErr, errs.ErrAuthSessionInvalid) {
		v.cookie.Clear(w)
	}
	return ctx, sessErr
}

func (v *SecurityProvider) createRequestSecurityContext(r *http.Request) (context.Context, error) {
	sess, sessErr := v.extractRequestSession(r)
	if sessErr != nil {
		return nil, sessErr
	}
	return v.makeVerifiedRequestContext(r.Context(), sess)
}

func (v *SecurityProvider) makeVerifiedRequestContext(ctx context.Context, sess *ent.UserAuthSession) (context.Context, error) {
	if verifyErr := v.verifySession(sess); verifyErr != nil {
		return nil, verifyErr
	}
	return execution.NewUserContext(ctx, sess), nil
}

func (v *SecurityProvider) verifySession(sess *ent.UserAuthSession) error {
	if sess == nil {
		return errs.ErrAuthSessionMissing
	}
	if sess.ExpiresAt.Before(time.Now()) {
		return errs.ErrAuthSessionExpired
	}
	return nil
}

func (v *SecurityProvider) extractRequestSession(r *http.Request) (*ent.UserAuthSession, error) {
	cookieId, cookieErr := v.cookie.Get(r)
	if cookieErr != nil {
		return nil, errs.ErrAuthSessionInvalid
	}
	if cookieId != uuid.Nil {
		sess, lookupErr := v.sessions.LookupSession(r.Context(), cookieId)
		if lookupErr != nil {
			if ent.IsNotFound(lookupErr) {
				return nil, errs.ErrAuthSessionInvalid
			}
			return nil, fmt.Errorf("lookup session: %w", lookupErr)
		}
		return sess, nil
	}

	var apiToken string
	if split := strings.Split(r.Header.Get("Authorization"), " "); len(split) == 2 && split[0] == "Bearer" {
		apiToken = split[1]
	}
	if apiToken != "" {
		return v.sessions.CreateForToken(r.Context(), apiToken)
	}

	return nil, errs.ErrAuthSessionMissing
}

// VerifyRequestSecurity passes when the identity has every scope one of the operation's options requires.
func (v *SecurityProvider) VerifyRequestSecurity(ctx context.Context, opts oapi.OperationSecurityOptions) error {
	ec := execution.GetContext(ctx)

	if ec.IsAnonymous() {
		return errs.ErrAuthSessionMissing
	}

	if len(opts) == 0 {
		return nil
	}
	for _, methodOpts := range opts {
		for _, methodScopes := range methodOpts {
			if v.scopesSatisfied(methodScopes, ec.Auth.Scopes) {
				return nil
			}
		}
	}
	return errs.ErrForbidden
}

func (v *SecurityProvider) scopesSatisfied(requiredScopes []string, authScopes []string) bool {
	for _, scope := range requiredScopes {
		if !slices.Contains(authScopes, scope) {
			return false
		}
	}
	return true
}

type DevelopmentSecurityProvider struct {
	sp       *SecurityProvider
	identity *rez.UserAuthProviderSession
}

func NewDevelopmentSecurityProvider(sp *SecurityProvider, identity *rez.UserAuthProviderSession) (*DevelopmentSecurityProvider, error) {
	return &DevelopmentSecurityProvider{sp: sp, identity: identity}, nil
}

func (p *DevelopmentSecurityProvider) CreateRequestSecurityContext(w http.ResponseWriter, r *http.Request) (context.Context, error) {
	slog.Warn("Authenticating with development override")
	sess, sessErr := p.sp.extractRequestSession(r)
	if sessErr != nil && errors.Is(sessErr, errs.ErrAuthSessionMissing) {
		sess, sessErr = p.sp.sessions.CreateFromUserAuthResponse(r.Context(), p.identity)
		if sessErr != nil {
			return nil, sessErr
		}
		p.sp.cookie.Set(w, sess)
	}
	return p.sp.makeVerifiedRequestContext(r.Context(), sess)
}

func (p *DevelopmentSecurityProvider) VerifyRequestSecurity(ctx context.Context, opts oapi.OperationSecurityOptions) error {
	return p.sp.VerifyRequestSecurity(ctx, opts)
}
