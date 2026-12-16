<script lang="ts">
	import type { Component, Snippet } from "svelte";
	import StatePanel from "$components/common/state-panel/StatePanel.svelte";
	import { cn } from "$lib/utils";

	type Props = {
		message: string;
		/** Says why the area is empty, such as where its data comes from. */
		detail?: string;
		/** Ways out, such as clearing a filter or going to the integrations list. */
		actions?: Snippet;
		/** `line` for an empty section or inside a bounded surface; `panel` for an empty page or list. */
		variant?: "line" | "panel";
		/** Optional icon component shown above the message in the `panel` variant. */
		icon?: Component;
		class?: string;
	};

	const { message, detail, actions, variant = "line", icon, class: className }: Props = $props();
</script>

{#if variant === "panel"}
	<StatePanel title={message} {detail} {icon} {actions} class={className} />
{:else if actions && !detail}
	<div
		class={cn(
			"flex flex-wrap items-center justify-between gap-x-4 gap-y-2 text-sm text-muted-foreground",
			className
		)}
	>
		<p>{message}</p>
		<div class="flex flex-wrap items-center gap-2 text-foreground">
			{@render actions()}
		</div>
	</div>
{:else}
	<div class={cn("flex flex-col gap-1.5 text-sm text-muted-foreground", className)}>
		<p>{message}</p>
		{#if detail}
			<p class="max-w-[72ch] text-xs text-muted-foreground">{detail}</p>
		{/if}
		{#if actions}
			<div class="flex flex-wrap items-center gap-2 pt-0.5 text-foreground">
				{@render actions()}
			</div>
		{/if}
	</div>
{/if}
