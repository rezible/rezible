// Package adminpanel serves the admin panel: read-only HTML pages across organizations, behind HTTP Basic
// authentication, on a listener that must stay private to the deployment.
package adminpanel

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/execution"
)

//go:embed templates/*.html
var templateFiles embed.FS

var pageTemplates = template.Must(template.New("").
	Funcs(template.FuncMap{"time": formatTime}).
	ParseFS(templateFiles, "templates/*.html"))

const shutdownTimeout = 10 * time.Second

type Panel struct {
	cfg rez.AdminPanelConfig
	db  rez.Database
}

// NewPanel returns the panel, or an error when its credentials are not configured.
func NewPanel(cfg rez.AdminPanelConfig, db rez.Database) (*Panel, error) {
	if cfg.Username == "" || cfg.Password == "" {
		return nil, errors.New("REZIBLE_ADMIN_PANEL_USERNAME and REZIBLE_ADMIN_PANEL_PASSWORD are required")
	}
	return &Panel{cfg: cfg, db: db}, nil
}

// Run serves the panel on its address until ctx ends.
func Run(ctx context.Context, cfg rez.AdminPanelConfig, db rez.Database) error {
	panel, panelErr := NewPanel(cfg, db)
	if panelErr != nil {
		return panelErr
	}
	server := &http.Server{
		Addr:              cfg.Address,
		Handler:           panel.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	served := make(chan error, 1)
	go func() {
		served <- server.ListenAndServe()
	}()
	slog.InfoContext(ctx, "admin panel listening", "address", cfg.Address)
	select {
	case serveErr := <-served:
		return fmt.Errorf("serve admin panel: %w", serveErr)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
}

// Handler serves the organization index and each organization's page, every route behind authentication.
func (p *Panel) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", p.serveIndex)
	mux.HandleFunc("GET /organizations/{tenantID}", p.serveOrganization)
	return p.authenticate(mux)
}

func (p *Panel) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, hasCredentials := r.BasicAuth()
		usernameMatches := subtle.ConstantTimeCompare([]byte(username), []byte(p.cfg.Username))
		passwordMatches := subtle.ConstantTimeCompare([]byte(password), []byte(p.cfg.Password))
		if !hasCredentials || usernameMatches&passwordMatches != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Rezible admin", charset="UTF-8"`)
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// systemContext is the identity the panel reads with: the system actor, which reads across organizations.
func (p *Panel) systemContext(r *http.Request) context.Context {
	return execution.NewRootContext(r.Context(), execution.KindSystem, execution.SourceHTTP)
}

func (p *Panel) serveIndex(w http.ResponseWriter, r *http.Request) {
	ctx := p.systemContext(r)
	page, pageErr := p.indexPage(ctx)
	if pageErr != nil {
		p.serveError(ctx, w, "read organization index", pageErr)
		return
	}
	p.render(ctx, w, "index.html", page)
}

func (p *Panel) serveOrganization(w http.ResponseWriter, r *http.Request) {
	tenantID, parseErr := strconv.Atoi(r.PathValue("tenantID"))
	if parseErr != nil {
		http.NotFound(w, r)
		return
	}
	ctx := p.systemContext(r)
	page, pageErr := p.organizationPage(ctx, tenantID, time.Now())
	if pageErr != nil {
		if ent.IsNotFound(pageErr) {
			http.NotFound(w, r)
			return
		}
		p.serveError(ctx, w, "read organization", pageErr)
		return
	}
	p.render(ctx, w, "organization.html", page)
}

func (p *Panel) render(ctx context.Context, w http.ResponseWriter, name string, page any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if renderErr := pageTemplates.ExecuteTemplate(w, name, page); renderErr != nil {
		slog.ErrorContext(ctx, "render admin panel page", "page", name, "error", renderErr)
	}
}

func (p *Panel) serveError(ctx context.Context, w http.ResponseWriter, action string, pageErr error) {
	slog.ErrorContext(ctx, "admin panel request failed", "action", action, "error", pageErr)
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

// formatTime shows a time or a time pointer in UTC, or that none is recorded.
func formatTime(value any) string {
	switch t := value.(type) {
	case time.Time:
		return t.UTC().Format("2006-01-02 15:04 UTC")
	case *time.Time:
		if t != nil {
			return t.UTC().Format("2006-01-02 15:04 UTC")
		}
	}
	return "Not recorded"
}
