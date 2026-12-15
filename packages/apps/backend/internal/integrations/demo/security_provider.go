package demoprovider

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/pkg/execution"
	oapiv1 "github.com/rezible/rezible/pkg/openapi/v1"
)

// SecurityProvider authenticates requests with the provider it wraps, and signs a request that carries no
// credentials in as the demo organization's admin.
type SecurityProvider struct {
	oapiv1.SecurityProvider
	sessions rez.AuthSessionService
	cookie   rez.AppAuthSessionCookie
}

func NewSecurityProvider(sp oapiv1.SecurityProvider, sessions rez.AuthSessionService, cookie rez.AppAuthSessionCookie) *SecurityProvider {
	return &SecurityProvider{SecurityProvider: sp, sessions: sessions, cookie: cookie}
}

func (p *SecurityProvider) AuthenticateRequest(w http.ResponseWriter, r *http.Request) (context.Context, error) {
	ctx, authErr := p.SecurityProvider.AuthenticateRequest(w, r)
	if !errors.Is(authErr, errs.ErrAuthSessionMissing) {
		return ctx, authErr
	}
	sess, sessErr := p.sessions.CreateFromUserAuthResponse(r.Context(), Identity())
	if sessErr != nil {
		return nil, fmt.Errorf("sign in demo admin: %w", sessErr)
	}
	p.cookie.Set(w, sess)
	return execution.NewUserContext(r.Context(), sess), nil
}
