<script lang="ts">
	import type { Snippet } from "svelte";
	import { cn } from "$lib/utils";

	type Props = {
		children: Snippet;
		/** Optional supporting column, ~320px, right of the main column when there is room. */
		context?: Snippet;
		/** Required when `context` is provided; used as the <aside> aria-label. */
		contextLabel?: string;
		class?: string;
	};

	const { children, context, contextLabel, class: className }: Props = $props();

	const hasContext = $derived(!!context);
</script>

<!-- Every page except the system map shares this one centred content width. -->
<div class={cn("@container/canvas min-w-0 flex-1", className)}>
	<div
		class={cn(
			"mx-auto flex w-full max-w-6xl flex-col gap-6 p-4 sm:p-6",
			hasContext &&
				"@min-[1000px]/canvas:grid @min-[1000px]/canvas:grid-cols-[minmax(0,1fr)_320px] @min-[1000px]/canvas:items-start"
		)}
	>
		<div class="flex min-w-0 flex-col gap-8">
			{@render children()}
		</div>
		{#if hasContext && context}
			<aside
				aria-label={contextLabel}
				class="flex min-w-0 flex-col gap-6 border-t pt-6 @min-[1000px]/canvas:border-t-0 @min-[1000px]/canvas:border-s @min-[1000px]/canvas:pt-0 @min-[1000px]/canvas:ps-6"
			>
				{@render context()}
			</aside>
		{/if}
	</div>
</div>
