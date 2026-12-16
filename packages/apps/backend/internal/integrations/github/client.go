package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v88/github"
	rez "github.com/rezible/rezible"
)

type githubClient struct {
	ii *InstalledIntegration
	// client authenticates as the installation.
	client *github.Client
}

// authorizeRequest checks that work may still make a request. Its error stops the request.
type authorizeRequest func(context.Context) error

// authorizedTransport checks authorization before every HTTP request, including the installation token requests
// the app transport makes on its own.
type authorizedTransport struct {
	base      http.RoundTripper
	authorize authorizeRequest
}

func (t *authorizedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if authorizeErr := t.authorize(request.Context()); authorizeErr != nil {
		return nil, authorizeErr
	}
	return t.base.RoundTrip(request)
}

// withAuthorization wraps the transport to check authorization before every request, or returns it as is when
// authorize is nil.
func withAuthorization(base http.RoundTripper, authorize authorizeRequest) http.RoundTripper {
	if authorize == nil {
		return base
	}
	return &authorizedTransport{base: base, authorize: authorize}
}

// newAppClient makes the installation's client. With authorize, every request it makes, token requests included, is
// checked first.
func newAppClient(cfg rez.IntegrationsConfigGithub, ii *InstalledIntegration, authorize authorizeRequest) (*githubClient, error) {
	transport, transportErr := ghinstallation.New(
		withAuthorization(http.DefaultTransport, authorize),
		cfg.App.AppID,
		ii.config.InstallationID,
		[]byte(cfg.App.PrivateKeyPEM),
	)
	if transportErr != nil {
		return nil, fmt.Errorf("create github app transport: %w", transportErr)
	}
	client, clientErr := github.NewClient(github.WithHTTPClient(&http.Client{Transport: transport}))
	if clientErr != nil {
		return nil, fmt.Errorf("create github client: %w", clientErr)
	}

	return &githubClient{ii: ii, client: client}, nil
}

func (c *githubClient) ListRepositories(ctx context.Context) ([]*github.Repository, error) {
	var all []*github.Repository
	opts := &github.RepositoryListByOrgOptions{
		ListOptions: github.ListOptions{PerPage: 100},
	}
	for page := 1; ; page++ {
		opts.Page = page
		repos, resp, listErr := c.client.Repositories.ListByOrg(ctx, c.ii.config.Org, opts)
		if listErr != nil {
			return nil, fmt.Errorf("list org repos page %d: %w", page, listErr)
		}
		all = append(all, repos...)
		if resp.NextPage == 0 {
			break
		}
	}
	return all, nil
}

// classifyRefusal marks a refusal retrying does not change with the sentinel: a repository the installation
// cannot read (403 without a rate limit, or 404) or revisions or content GitHub does not know or cannot process
// (404, 422). Rate limits, server errors and transport failures stay retryable.
func classifyRefusal(readErr error, sentinel error) error {
	if isRateLimited(readErr) {
		return readErr
	}
	switch statusOf(readErr) {
	case http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %w", sentinel, readErr)
	}
	return readErr
}

// isRateLimited reports whether GitHub refused the request for a primary or secondary rate limit.
func isRateLimited(requestErr error) bool {
	var rateLimited *github.RateLimitError
	var abuseLimited *github.AbuseRateLimitError
	return errors.As(requestErr, &rateLimited) || errors.As(requestErr, &abuseLimited)
}

// statusOf is a GitHub error response's status, or 0.
func statusOf(requestErr error) int {
	var response *github.ErrorResponse
	if errors.As(requestErr, &response) && response.Response != nil {
		return response.Response.StatusCode
	}
	return 0
}
