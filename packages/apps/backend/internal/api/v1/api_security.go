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

// AuthenticateRequest authenticates with the bearer token when the request carries one, without reading the
// session cookie, and otherwise with the session cookie.
func (v *SecurityProvider) AuthenticateRequest(w http.ResponseWriter, r *http.Request) (context.Context, error) {
	if bearer, present := v.bearerToken(r); present {
		if bearer == "" {
			return nil, errs.ErrAuthSessionInvalid
		}
		return v.makeTokenRequestContext(r.Context(), bearer)
	}
	ctx, sessErr := v.createSessionSecurityContext(r)
	// A rejected cookie can never succeed again, so clear it rather than have the browser keep sending it.
	if errors.Is(sessErr, errs.ErrAuthSessionExpired) || errors.Is(sessErr, errs.ErrAuthSessionInvalid) {
		v.cookie.Clear(w)
	}
	return ctx, sessErr
}

func (v *SecurityProvider) createSessionSecurityContext(r *http.Request) (context.Context, error) {
	sess, sessErr := v.extractRequestSession(r)
	if sessErr != nil {
		return nil, sessErr
	}
	return v.makeVerifiedRequestContext(r.Context(), sess)
}

// makeTokenRequestContext runs as the token's user, with the role the user has now and only the token's scopes.
func (v *SecurityProvider) makeTokenRequestContext(ctx context.Context, bearer string) (context.Context, error) {
	token, tokenErr := v.sessions.CreateForToken(ctx, bearer)
	if tokenErr != nil {
		return nil, tokenErr
	}
	if token == nil || token.User == nil {
		return nil, errs.ErrAuthSessionInvalid
	}
	identity := execution.TokenIdentity{
		TenantID:  token.User.TenantID,
		UserID:    token.User.ID,
		Role:      token.User.Role,
		TokenID:   token.ID,
		Kind:      token.Kind,
		ExpiresAt: token.ExpiresAt,
		Audience:  token.Audience,
		Scopes:    token.Scopes,
	}
	tokenCtx, identityErr := execution.NewTokenContext(ctx, identity)
	if identityErr != nil {
		slog.ErrorContext(ctx, "rejected invalid bearer token record", "error", identityErr)
		return nil, errs.ErrAuthSessionInvalid
	}
	return tokenCtx, nil
}

// A malformed bearer attempt must never fall back to a cookie or the development identity.
func (v *SecurityProvider) bearerToken(r *http.Request) (string, bool) {
	values := r.Header.Values("Authorization")
	for _, value := range values {
		fields := strings.Fields(value)
		if len(fields) == 0 || !strings.EqualFold(fields[0], "Bearer") {
			continue
		}
		if len(values) != 1 || len(fields) != 2 {
			return "", true
		}
		return fields[1], true
	}
	return "", false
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
	return nil, errs.ErrAuthSessionMissing
}

// VerifyRequestSecurity passes when the identity authenticated with one of the operation's methods and has
// every scope that method requires. Only a session satisfies app-cookie, and only an agent access token satisfies
// api-token. Any other method fails.
func (v *SecurityProvider) VerifyRequestSecurity(ctx context.Context, opts oapi.OperationSecurityOptions) error {
	ec := execution.GetContext(ctx)

	if ec.IsAnonymous() {
		return errs.ErrAuthSessionMissing
	}

	if len(opts) == 0 {
		return nil
	}
	for _, methodOpts := range opts {
		for method, methodScopes := range methodOpts {
			if v.methodSatisfied(ec, method) && v.scopesSatisfied(methodScopes, ec.Auth.Scopes) {
				return nil
			}
		}
	}
	return errs.ErrForbidden
}

func (v *SecurityProvider) methodSatisfied(ec execution.Context, method oapi.SecurityMethodKind) bool {
	token, viaToken := ec.Token()
	switch method {
	case oapi.SecurityMethodAppCookie:
		return ec.IsUser() && !viaToken
	case oapi.SecurityMethodApiToken:
		return viaToken && token.Kind == rez.TokenKindAgentAccess
	default:
		return false
	}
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

func (p *DevelopmentSecurityProvider) AuthenticateRequest(w http.ResponseWriter, r *http.Request) (context.Context, error) {
	slog.Warn("Authenticating with development override")
	if _, present := p.sp.bearerToken(r); present {
		return p.sp.AuthenticateRequest(w, r)
	}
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
