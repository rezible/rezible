package genkit

import (
	"context"
	"testing"

	"github.com/firebase/genkit/go/ai"
	"github.com/stretchr/testify/require"

	rezai "github.com/rezible/rezible/pkg/ai"
)

func TestDefinedToolStrictness(t *testing.T) {
	countLogs := func(context.Context, rezai.CountLogsArgs) (*rezai.CountLogsToolResult, error) { return nil, nil }

	t.Run("a tool leaves strictness to the provider by default", func(t *testing.T) {
		definition := makeDefinedTool(rezai.CountLogsTool, countLogs).Definition()
		require.NotContains(t, definition.Metadata, "strict")
	})

	t.Run("a tool that is not strict tells the provider so", func(t *testing.T) {
		definition := makeDefinedTool(rezai.CountLogsTool.NotStrict(), countLogs).Definition()
		require.Equal(t, false, definition.Metadata["strict"])
	})
}

func TestDefinedToolDescriptionsKeepTheirCommas(t *testing.T) {
	description := func(tool ai.Tool, property string) string {
		properties := tool.Definition().InputSchema["properties"].(map[string]any)
		return properties[property].(map[string]any)["description"].(string)
	}
	readOutput := func(context.Context, rezai.ReadInvestigationOutputToolInput) (*rezai.InvestigationOutputToolResult, error) {
		return nil, nil
	}
	listServices := func(context.Context, rezai.ListServicesArgs) (*rezai.TextToolResult, error) { return nil, nil }

	// A comma in a jsonschema tag's description is escaped; the defined tool's description keeps it.
	require.Contains(t, description(makeDefinedTool(rezai.ReadInvestigationOutputTool, readOutput), "version_ref"), "report, finding or hypothesis")
	require.Contains(t, description(makeDefinedTool(rezai.ListServicesTool, listServices), "name"), "must contain, compared after")
}
