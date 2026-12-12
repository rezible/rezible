import {
	client,
	createAgentAccessTokenMutation,
	listAgentAccessTokensOptions,
	listAgentAccessTokensQueryKey,
	revokeAgentAccessTokenMutation,
	type ApiError,
	type CreatedAgentAccessToken,
} from "$lib/api";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context } from "runed";
import { toast } from "svelte-sonner";

import {
	defaultTokenLifetimeDays,
	maxTokenLifetimeDays,
	mcpEndpoint,
	mcpSetupSnippet,
} from "$features/settings/lib/agentAccessTokens";

const dayMs = 24 * 60 * 60 * 1000;

/** The signed-in user's agent access tokens, which coding agents use to read Rezible over MCP. */
export class AgentAccessTokensController {
	private queryClient = useQueryClient();

	tokensQuery = createQuery(() => listAgentAccessTokensOptions());

	name = $state("");
	lifetimeDays = $state(defaultTokenLifetimeDays);
	actionError = $state<ApiError>();
	revokingId = $state<string>();
	// The secret is returned once, by the request that created it, and kept only until dismissed.
	created = $state<CreatedAgentAccessToken>();

	readonly maxLifetimeDays = maxTokenLifetimeDays;
	readonly endpoint = mcpEndpoint(client.getConfig().baseUrl ?? "/api/v1", window.location.origin);

	setupSnippet = $derived(this.created ? mcpSetupSnippet(this.endpoint, this.created.secret) : "");
	canCreate = $derived(
		this.name.trim() !== "" && this.lifetimeDays >= 1 && this.lifetimeDays <= maxTokenLifetimeDays
	);

	private invalidate = () =>
		this.queryClient.invalidateQueries({ queryKey: listAgentAccessTokensQueryKey() });

	private createMut = createMutation(() => ({
		...createAgentAccessTokenMutation(),
		onSuccess: async ({ data }) => {
			this.actionError = undefined;
			this.created = data;
			this.name = "";
			await this.invalidate();
		},
		onError: (err) => {
			this.actionError = err;
		},
	}));
	creating = $derived(this.createMut.isPending);

	private revokeMut = createMutation(() => ({
		...revokeAgentAccessTokenMutation(),
		onSuccess: async ({ data }) => {
			this.actionError = undefined;
			if (this.created?.token.id === data.id) {
				this.created = undefined;
			}
			toast.success("Token revoked.");
			await this.invalidate();
		},
		onError: (err) => {
			this.actionError = err;
		},
		onSettled: () => {
			this.revokingId = undefined;
		},
	}));

	create = () => {
		if (!this.canCreate) {
			return;
		}
		const expiresAt = new Date(Date.now() + this.lifetimeDays * dayMs).toISOString();
		this.createMut.mutate({ body: { attributes: { name: this.name.trim(), expiresAt } } });
	};

	revoke = (id: string) => {
		this.revokingId = id;
		this.revokeMut.mutate({ path: { id } });
	};

	dismissCreated = () => {
		this.created = undefined;
	};

	copy = async (text: string, label: string) => {
		try {
			await navigator.clipboard.writeText(text);
			toast.success(`${label} copied.`);
		} catch {
			toast.error(`Unable to copy the ${label.toLowerCase()}.`);
		}
	};
}

const ctx = new Context<AgentAccessTokensController>("AgentAccessTokensController");
export const initAgentAccessTokensController = () => ctx.set(new AgentAccessTokensController());
export const useAgentAccessTokensController = () => ctx.get();
