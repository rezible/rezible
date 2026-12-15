package github

import (
	"testing"

	"github.com/google/go-github/v88/github"
	rez "github.com/rezible/rezible"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeTestIntegration() *Integration {
	cfg := rez.IntegrationsConfigGithub{}
	cfg.App.AppID = 123
	cfg.App.ClientID = "client-id"
	cfg.App.ClientSecret = "client-secret"
	intg := &Integration{cfg: cfg}
	return intg
}

func TestOAuth2Config(t *testing.T) {
	intg := makeTestIntegration()

	oauthCfg := intg.OAuth2Config()
	require.NotNil(t, oauthCfg)
	assert.Equal(t, "client-id", oauthCfg.ClientID)
	assert.Equal(t, "client-secret", oauthCfg.ClientSecret)
	assert.Equal(t, "https://github.com/login/oauth/authorize", oauthCfg.Endpoint.AuthURL)
	assert.Equal(t, "https://github.com/login/oauth/access_token", oauthCfg.Endpoint.TokenURL)

	authURL := oauthCfg.AuthCodeURL("state-value")
	assert.Contains(t, authURL, "client_id=client-id")
	assert.Contains(t, authURL, "state=state-value")
}

func TestExtractIntegrationOptionsFromToken(t *testing.T) {
	intg := makeTestIntegration()

	installations := []*github.Installation{
		{
			ID:      new(int64(456)),
			AppID:   new(int64(123)),
			Account: &github.User{ID: new(int64(789)), Login: new("myorg")},
		},
	}

	options, optionsErr := intg.makeInstallationTargetOptions(installations)
	require.NoError(t, optionsErr)
	require.Len(t, options, 1)
	assert.Equal(t, "789", options[0].Config.InstallationTargetRef().ResourceRef)
	assert.Equal(t, "myorg", options[0].DisplayName)
}

func TestExtractIntegrationOptionsFromToken_NoInstallations(t *testing.T) {
	intg := &Integration{}

	_, optionsErr := intg.makeInstallationTargetOptions(nil)
	require.Error(t, optionsErr)
	assert.Contains(t, optionsErr.Error(), "no valid github app installations")
}

func TestExtractIntegrationOptionsFromToken_MultipleInstallations(t *testing.T) {
	intg := &Integration{}
	installations := []*github.Installation{
		{ID: new(int64(1)), Account: &github.User{ID: new(int64(101)), Login: new("org-one")}},
		{ID: new(int64(2)), Account: &github.User{ID: new(int64(102)), Login: new("org-two")}},
	}
	options, optionsErr := intg.makeInstallationTargetOptions(installations)
	require.NoError(t, optionsErr)
	require.Len(t, options, 2)
	assert.Equal(t, "101", options[0].Config.InstallationTargetRef().ResourceRef)
	assert.Equal(t, "102", options[1].Config.InstallationTargetRef().ResourceRef)
}
