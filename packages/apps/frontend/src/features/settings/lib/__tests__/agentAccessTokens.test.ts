import { expect, test } from "bun:test";
import { mcpEndpoint } from "../agentAccessTokens";

test("the MCP endpoint sits beside the versioned API under its base path", () => {
	expect(mcpEndpoint("/api/v1", "https://rez.example.com")).toBe("https://rez.example.com/api/mcp");
	expect(mcpEndpoint("/api/v1/", "https://rez.example.com")).toBe("https://rez.example.com/api/mcp");
});
