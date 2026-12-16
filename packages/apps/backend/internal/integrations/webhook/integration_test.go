package webhook

import (
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/rezible/rezible/ent"
	"github.com/rezible/rezible/pkg/errs"
	"github.com/rezible/rezible/test"
)

type IntegrationSuite struct {
	test.Suite
}

func TestIntegrationSuite(t *testing.T) {
	suite.Run(t, &IntegrationSuite{Suite: test.NewSuite()})
}

func (s *IntegrationSuite) TestInstallationConfigAcceptsOnlyAKnownPreset() {
	i := &Integration{}

	config, configErr := i.NewInstallationConfig([]byte(`{"preset":"deployment"}`))
	s.Require().NoError(configErr)
	encoded, encodeErr := config.Encode()
	s.Require().NoError(encodeErr)
	s.JSONEq(`{"preset":"deployment"}`, string(encoded))

	other, otherErr := i.NewInstallationConfig([]byte(`{"preset":"deployment"}`))
	s.Require().NoError(otherErr)
	s.NotEqual(config.InstallationTargetRef(), other.InstallationTargetRef(), "each installation has its own reference")

	saved := &ent.Integration{ProviderInstallationRef: config.InstallationTargetRef().ResourceRef, InstallationConfig: encoded}
	for range 2 {
		installed, installedErr := i.GetInstalledIntegration(saved)
		s.Require().NoError(installedErr)
		s.Equal(config, installed.Config(), "the saved preset and reference are restored")
	}

	for _, raw := range []string{`{"preset":"incident"}`, `{"preset":""}`, `{}`, `null`, ``, `{"preset":`} {
		_, rejectErr := i.NewInstallationConfig([]byte(raw))
		s.ErrorIs(rejectErr, errs.ErrInvalidInput, "config %q", raw)
	}
}

func (s *IntegrationSuite) TestUserSettingsCannotBeSet() {
	i := &Integration{}

	s.NoError(i.ValidateUserSettings(nil))
	s.NoError(i.ValidateUserSettings([]byte(`{}`)))
	s.ErrorIs(i.ValidateUserSettings([]byte(`{"preset": "incident"}`)), errs.ErrInvalidInput)
}
