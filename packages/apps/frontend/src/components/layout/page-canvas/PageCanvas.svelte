<script lang="ts">
	import type { Snippet } from "svelte";
	import { cn } from "$lib/utils";

	type Props = {
		children: Snippet;
		/** Optional supporting column, ~320px, right of the main column when there is room. */
		context?: Snippet;
		/** Required when `context` is provided; used as the <aside> aria-label. */
		contextLabel?: string;
		/** Whether the canvas adds outer page padding. Set false inside embedded specimens. */
		padded?: boolean;
		/** Whether the main column fills the viewport height so a child can scroll its own content. */
		fill?: boolean;
		class?: string;
	};

	const {
		children,
		context,
		contextLabel,
		padded = true,
		fill = false,
		class: className,
	}: Props = $props();

	const hasContext = $derived(!!context);
</script>

<!-- Every page except the system map shares this one start-aligned content width. -->
<div class={cn("@container/canvas min-w-0 flex-1", fill && "flex min-h-0 flex-col", className)}>
	<div
		class={cn(
			"flex w-full max-w-6xl flex-col gap-6",
			fill && "min-h-0 flex-1",
			padded && "p-(--page-inset)",
			hasContext &&
				"@min-[1000px]/canvas:grid @min-[1000px]/canvas:grid-cols-[minmax(0,1fr)_320px] @min-[1000px]/canvas:items-start"
		)}
	>
		<div class={cn("flex min-w-0 flex-col gap-8", fill && "min-h-0 flex-1")}>
			{@render children()}
		</div>
		{#if hasContext && context}
			<aside
				aria-label={contextLabel}
				class="flex min-w-0 flex-col gap-5 rounded-lg border bg-card p-4"
			>
				{@render context()}
			</aside>
		{/if}
	</div>
</div>
