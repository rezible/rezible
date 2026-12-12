package v1

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/rezible/rezible/ent"
)

func TestIncidentFromEntExposesTheExternalReference(t *testing.T) {
	managed := &ent.Incident{ID: uuid.New(), Title: "Checkout outage", DeclaredByID: new(uuid.New())}
	managedJSON, managedErr := json.Marshal(IncidentFromEnt(managed).Attributes)
	require.NoError(t, managedErr)
	require.NotContains(t, string(managedJSON), `"ref"`, "a managed incident has no external reference")

	observed := &ent.Incident{
		ID:                  uuid.New(),
		Title:               "Search outage",
		Provider:            new("provider-a"),
		ProviderNamespace:   new("incidents"),
		ProviderResourceRef: new("incident-1"),
	}
	observedJSON, observedErr := json.Marshal(IncidentFromEnt(observed).Attributes)
	require.NoError(t, observedErr)
	var decoded struct {
		Ref *ProviderResourceRef `json:"ref"`
	}
	require.NoError(t, json.Unmarshal(observedJSON, &decoded))
	require.Equal(t, &ProviderResourceRef{Provider: "provider-a", ProviderNamespace: "incidents", ResourceRef: "incident-1"}, decoded.Ref)
}
