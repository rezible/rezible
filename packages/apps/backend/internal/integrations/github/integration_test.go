package github

import (
	"encoding/json"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/integrations"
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
	assert.Contains(t, optionsErr.Error(), "no github organizations")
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

func TestRepositoryReadsNeedAppCredentials(t *testing.T) {
	intg := makeTestIntegration()
	config, encodeErr := json.Marshal(InstallationConfig{Org: "Acme", AccountID: 1001, InstallationID: 5})
	require.NoError(t, encodeErr)
	saved := &ent.Integration{Provider: ProviderName, Name: integrationName, ProviderInstallationRef: "1001", InstallationConfig: config}
	repository := rez.ProviderResourceRef{Provider: ProviderName, ProviderNamespace: "1001", ResourceRef: "42"}

	withoutKey, withoutKeyErr := intg.newInstalledIntegration(saved)
	require.NoError(t, withoutKeyErr)
	require.Equal(t, []string{"event_sync", integrations.CapabilityCodeChanges}, withoutKey.Capabilities(), "code changes are still reported")
	require.False(t, withoutKey.ReadsRepository(repository))

	intg.cfg.App.PrivateKeyPEM = "private-key"
	withKey, withKeyErr := intg.newInstalledIntegration(saved)
	require.NoError(t, withKeyErr)
	require.Equal(t, []string{"event_sync", integrations.CapabilityCodeChanges, integrations.CapabilityRepositories}, withKey.Capabilities())
	require.True(t, withKey.ReadsRepository(repository))
}
