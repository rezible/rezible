package github

import (
	"context"
	"fmt"
	"net/http"

	"github.com/bradleyfalzon/ghinstallation/v2"
	gh "github.com/google/go-github/v88/github"
	rez "github.com/rezible/rezible"
	"golang.org/x/oauth2"
)

func (i *Integration) OAuthInstallRequired() bool {
	return true
}

func (i *Integration) OAuth2Config() *oauth2.Config {
	return &oauth2.Config{
		ClientID:     i.cfg.App.ClientID,
		ClientSecret: i.cfg.App.ClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL:   "https://github.com/login/oauth/authorize",
			TokenURL:  "https://github.com/login/oauth/access_token",
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}
}

// setupClients are the GitHub clients that find the installations a user may connect.
type setupClients struct {
	// user authenticates as the user who is setting up the integration.
	user *gh.Client
	// app authenticates as the GitHub app.
	app *gh.Client
}

func newSetupClients(cfg rez.IntegrationsConfigGithub, accessToken string) (*setupClients, error) {
	user, userErr := gh.NewClient(gh.WithAuthToken(accessToken))
	if userErr != nil {
		return nil, fmt.Errorf("create github user client: %w", userErr)
	}
	transport, transportErr := ghinstallation.NewAppsTransport(http.DefaultTransport, cfg.App.AppID, []byte(cfg.App.PrivateKeyPEM))
	if transportErr != nil {
		return nil, fmt.Errorf("create github app transport: %w", transportErr)
	}
	app, appErr := gh.NewClient(gh.WithHTTPClient(&http.Client{Transport: transport}))
	if appErr != nil {
		return nil, fmt.Errorf("create github app client: %w", appErr)
	}
	return &setupClients{user: user, app: app}, nil
}

// RetrieveInstallationTargetOptions offers the organizations the user may connect: each organization where the user
// is an active admin and this app is installed and not suspended.
func (i *Integration) RetrieveInstallationTargetOptions(ctx context.Context, t *oauth2.Token) ([]rez.IntegrationInstallationTarget, error) {
	if t == nil || t.AccessToken == "" {
		return nil, fmt.Errorf("missing access token")
	}
	clients, clientsErr := i.newSetupClients(t.AccessToken)
	if clientsErr != nil {
		return nil, clientsErr
	}
	visible, listErr := clients.listUserInstallations(ctx)
	if listErr != nil {
		return nil, fmt.Errorf("list github installations: %w", listErr)
	}
	var connectable []*gh.Installation
	for _, candidate := range visible {
		if candidate.GetAppID() != i.cfg.App.AppID || candidate.GetTargetType() != "Organization" {
			continue
		}
		verified, verifyErr := clients.verifyConnectable(ctx, candidate.GetID())
		if verifyErr != nil {
			return nil, verifyErr
		}
		if verified != nil && verified.GetAppID() == i.cfg.App.AppID {
			connectable = append(connectable, verified)
		}
	}
	return i.makeInstallationTargetOptions(connectable)
}

func (c *setupClients) listUserInstallations(ctx context.Context) ([]*gh.Installation, error) {
	var all []*gh.Installation
	opts := &gh.ListOptions{PerPage: 100}
	for page := 1; ; page++ {
		opts.Page = page
		installations, resp, listErr := c.user.Apps.ListUserInstallations(ctx, opts)
		if listErr != nil {
			return nil, fmt.Errorf("list user installations page %d: %w", page, listErr)
		}
		all = append(all, installations...)
		if resp.NextPage == 0 {
			break
		}
	}
	return all, nil
}

// verifyConnectable returns the installation as the app reads it, or nil when it is suspended, not on an
// organization, or the user is not an active admin of its organization. Seeing an installation is not enough: a
// repository collaborator sees the installations of the repository's organization.
func (c *setupClients) verifyConnectable(ctx context.Context, installationID int64) (*gh.Installation, error) {
	installation, _, getErr := c.app.Apps.GetInstallation(ctx, installationID)
	if getErr != nil {
		return nil, fmt.Errorf("get github installation %d: %w", installationID, getErr)
	}
	if installation.SuspendedAt != nil || installation.GetTargetType() != "Organization" || installation.GetAccount().GetID() == 0 {
		return nil, nil
	}
	membership, _, membershipErr := c.user.Organizations.GetOrgMembership(ctx, "", installation.GetAccount().GetLogin())
	if membershipErr != nil {
		if statusOf(membershipErr) == http.StatusNotFound || statusOf(membershipErr) == http.StatusForbidden {
			return nil, nil
		}
		return nil, fmt.Errorf("get github organization membership: %w", membershipErr)
	}
	if membership.GetState() != "active" || membership.GetRole() != "admin" {
		return nil, nil
	}
	return installation, nil
}

func (i *Integration) makeInstallationTargetOptions(installations []*gh.Installation) ([]rez.IntegrationInstallationTarget, error) {
	if len(installations) == 0 {
		return nil, fmt.Errorf("no github organizations you administer have the app installed")
	}
	options := make([]rez.IntegrationInstallationTarget, 0, len(installations))
	for _, inst := range installations {
		cfg, cfgErr := i.MakeInstallationConfigFromGithub(inst)
		if cfgErr != nil {
			return nil, fmt.Errorf("make installation config: %w", cfgErr)
		}
		options = append(options, rez.IntegrationInstallationTarget{
			DisplayName: cfg.Org,
			Config:      cfg,
		})
	}
	return options, nil
}
