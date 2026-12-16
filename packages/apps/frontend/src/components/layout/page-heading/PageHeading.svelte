<script lang="ts">
	import type { Snippet } from "svelte";
	import { page } from "$app/state";
	import { useOptionalAppShell } from "$lib/app-shell.svelte";
	import type { StatusPresentation } from "$components/common/status-badge/status";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import { cn } from "$lib/utils";

	type Props = {
		title: string;
		id?: string;
		status?: StatusPresentation;
		description?: string;
		/** One metadata line beneath the description. Wrap each fact in `ListRowFact`. */
		facts?: Snippet;
		/** Optional tile rendered to the left of the title block. */
		media?: Snippet;
		/** Use `h2` or `h3` in isolated design-system specimens so the page keeps a single `<h1>`. */
		as?: "h1" | "h2" | "h3";
		class?: string;
	};

	const { title, id, status, description, facts, media, as = "h1", class: className }: Props = $props();

	const shell = useOptionalAppShell();

	const registerPrimaryHeading = (node: HTMLElement) => {
		if (!shell || as !== "h1") {
			return {};
		}
		shell.registerContentHeading(node, page.url.pathname);
		return {
			destroy() {
				shell.unregisterContentHeading(node);
			},
		};
	};
</script>

<header class={cn("flex items-start gap-4", className)}>
	{#if media}
		<div class="shrink-0">
			{@render media()}
		</div>
	{/if}

	<div class="flex min-w-0 flex-1 flex-col gap-2">
		<div class="flex flex-wrap items-center gap-x-3 gap-y-1">
			{#if as === "h1"}
				<h1
					{id}
					tabindex="-1"
					use:registerPrimaryHeading
					class="type-headline wrap-anywhere outline-none"
				>
					{title}
				</h1>
			{:else}
				<svelte:element this={as} {id} class="type-headline wrap-anywhere outline-none">
					{title}
				</svelte:element>
			{/if}
			{#if status}
				<StatusBadge {status} />
			{/if}
		</div>

		{#if description}
			<p class="type-lead max-w-[72ch] whitespace-pre-wrap text-muted-foreground wrap-anywhere">
				{description}
			</p>
		{/if}

		{#if facts}
			<div
				class="heading-facts flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-muted-foreground"
			>
				{@render facts()}
			</div>
		{/if}
	</div>
</header>

<style>
	/* The separator ends each fact but the last, so a wrapped line never starts with one. */
	.heading-facts > :global([data-slot="list-row-fact"]:not(:last-child))::after {
		content: "·";
		content: "·" / "";
	}
</style>
