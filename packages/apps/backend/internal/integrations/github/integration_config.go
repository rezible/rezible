package github

import (
	"encoding/json"
	"fmt"
	"strconv"

	gh "github.com/google/go-github/v88/github"

	rez "github.com/rezible/rezible"
)

func (i *Integration) MakeInstallationConfigFromGithub(inst *gh.Installation) (*InstallationConfig, error) {
	if inst.GetAppID() != i.cfg.App.AppID {
		return nil, fmt.Errorf("invalid app id %d", inst.GetAppID())
	}
	cfg := &InstallationConfig{
		Org:            inst.GetAccount().GetLogin(),
		AccountID:      inst.GetAccount().GetID(),
		InstallationID: inst.GetID(),
	}
	if validateErr := cfg.validate(); validateErr != nil {
		return nil, validateErr
	}
	return cfg, nil
}

// parseInstallationConfig decodes and validates an installation's stored config.
func parseInstallationConfig(raw []byte) (*InstallationConfig, error) {
	var cfg InstallationConfig
	if decodeErr := json.Unmarshal(raw, &cfg); decodeErr != nil {
		return nil, decodeErr
	}
	if validateErr := cfg.validate(); validateErr != nil {
		return nil, validateErr
	}
	return &cfg, nil
}

type InstallationConfig struct {
	Org            string
	AccountID      int64
	InstallationID int64
}

func (ic *InstallationConfig) validate() error {
	if ic.AccountID == 0 {
		return fmt.Errorf("github installation is missing account id")
	}
	if ic.InstallationID == 0 {
		return fmt.Errorf("github installation is missing installation id")
	}
	return nil
}

func (ic *InstallationConfig) Encode() ([]byte, error) {
	return json.Marshal(&ic)
}

func (ic *InstallationConfig) InstallationTargetRef() rez.ProviderResourceRef {
	return rez.ProviderResourceRef{
		Provider:          ProviderName,
		ProviderNamespace: integrationName,
		ResourceRef:       strconv.FormatInt(ic.AccountID, 10),
	}
}
