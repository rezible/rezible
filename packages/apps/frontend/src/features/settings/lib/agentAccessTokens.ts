import type { AgentAccessToken } from "$lib/api";

/** How long a new agent access token lasts unless another lifetime is chosen. */
export const defaultTokenLifetimeDays = 90;
/** The longest lifetime the server accepts. */
export const maxTokenLifetimeDays = 365;

export type TokenState = "active" | "revoked" | "expired";

export function tokenState(token: AgentAccessToken, now = Date.now()): TokenState {
	if (token.attributes.revokedAt) {
		return "revoked";
	}
	if (Date.parse(token.attributes.expiresAt) <= now) {
		return "expired";
	}
	return "active";
}

export const tokenStateLabels: Record<TokenState, string> = {
	active: "Active",
	revoked: "Revoked",
	expired: "Expired",
};

/**
 * The MCP endpoint, which the server mounts beside the versioned API under the same base path.
 * The API base is relative, so the endpoint is resolved against the page's origin.
 */
export function mcpEndpoint(apiBaseUrl: string, origin: string): string {
	const base = new URL(apiBaseUrl.endsWith("/") ? apiBaseUrl : `${apiBaseUrl}/`, origin);
	return new URL("../mcp", base).toString();
}

/** A coding agent's MCP server entry, with the token as its bearer credential. */
export function mcpSetupSnippet(endpoint: string, secret: string): string {
	const config = {
		mcpServers: {
			rezible: {
				type: "http",
				url: endpoint,
				headers: { Authorization: `Bearer ${secret}` },
			},
		},
	};
	return JSON.stringify(config, null, 2);
}
