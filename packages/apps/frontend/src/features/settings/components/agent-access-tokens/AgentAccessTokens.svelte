<script lang="ts">
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import * as Card from "$components/ui/card";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import { Input } from "$components/ui/input";
	import { Label } from "$components/ui/label";

	import { tokenState, tokenStateLabels } from "$features/settings/lib/agentAccessTokens";

	import { initAgentAccessTokensController } from "./controller.svelte";

	const ctrl = initAgentAccessTokensController();
</script>

<Card.Root>
	<Card.Header>
		<SectionHeading title="Agent access tokens" />
		<Card.Description>
			A token lets a coding agent read operational memory and situation summaries as you, over MCP. It
			reads only, and reaches no other part of Rezible. Revoking a token stops it at once.
		</Card.Description>
	</Card.Header>
	<Card.Content class="flex flex-col gap-4">
		{#if ctrl.actionError}
			<InlineAlert bind:error={ctrl.actionError} />
		{/if}

		<form
			class="flex max-w-xl flex-wrap items-end gap-3"
			onsubmit={(event) => {
				event.preventDefault();
				ctrl.create();
			}}
		>
			<div class="grid min-w-48 flex-1 gap-1.5">
				<Label for="agent-token-name">Name</Label>
				<Input id="agent-token-name" placeholder="Work laptop" bind:value={ctrl.name} />
			</div>
			<div class="grid w-32 gap-1.5">
				<Label for="agent-token-lifetime">Expires in days</Label>
				<Input
					id="agent-token-lifetime"
					type="number"
					min={1}
					max={ctrl.maxLifetimeDays}
					bind:value={ctrl.lifetimeDays}
				/>
			</div>
			<Button type="submit" disabled={!ctrl.canCreate || ctrl.creating}>Create token</Button>
		</form>

		{#if ctrl.created}
			<section class="flex flex-col gap-2 rounded-md border p-3" aria-label="New token">
				<p class="text-sm">
					Copy the token now; it is not shown again. Add this server to the coding agent's MCP
					configuration:
				</p>
				<pre
					class="overflow-x-auto rounded bg-muted p-2 text-xs"><code>{ctrl.setupSnippet}</code></pre>
				<div class="flex flex-wrap gap-2">
					<Button
						size="sm"
						variant="outline"
						onclick={() => ctrl.copy(ctrl.setupSnippet, "Configuration")}
					>
						Copy configuration
					</Button>
					<Button
						size="sm"
						variant="outline"
						onclick={() => ctrl.copy(ctrl.created?.secret ?? "", "Token")}
					>
						Copy token
					</Button>
					<Button size="sm" variant="ghost" onclick={ctrl.dismissCreated}>Done</Button>
				</div>
			</section>
		{/if}

		<LoadingQueryWrapper query={ctrl.tokensQuery}>
			{#snippet view(tokens)}
				{#if tokens.length === 0}
					<p class="text-sm text-muted-foreground">No agent access tokens.</p>
				{/if}
				<ul class="flex flex-col divide-y">
					{#each tokens as token (token.id)}
						{@const state = tokenState(token)}
						<li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-sm">
							<span class="font-medium">{token.attributes.name}</span>
							<Badge variant={state === "active" ? "secondary" : "outline"}>
								{tokenStateLabels[state]}
							</Badge>
							<span class="text-xs text-muted-foreground">
								Expires <Timestamp value={token.attributes.expiresAt} />
							</span>
							<span class="text-xs text-muted-foreground">
								{#if token.attributes.lastUsedAt}
									Last used <Timestamp value={token.attributes.lastUsedAt} />
								{:else}
									Never used
								{/if}
							</span>
							{#if state === "active"}
								<Button
									class="ms-auto"
									size="xs"
									variant="ghost"
									disabled={ctrl.revokingId === token.id}
									onclick={() => ctrl.revoke(token.id)}
								>
									Revoke
								</Button>
							{/if}
						</li>
					{/each}
				</ul>
			{/snippet}
		</LoadingQueryWrapper>
	</Card.Content>
</Card.Root>
