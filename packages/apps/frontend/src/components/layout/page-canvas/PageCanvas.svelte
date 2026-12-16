<script lang="ts">
	import type { Snippet } from "svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import { cn } from "$lib/utils";

	type Props = {
		children: Snippet;
		/**
		 * Optional supporting column, ~320px, right of the main column when there is room. With room for both,
		 * the canvas fits the height available to it and each column scrolls on its own; otherwise the columns
		 * stack and scroll with the page.
		 */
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

<!--
	Every page except the system map shares this one start-aligned content width.
	Side by side, the grid takes the canvas height, which the flex parent bounds, so the insets stay in place
	while the columns scroll. Their children keep their own height instead of shrinking to fit.
	The main scrollbar uses part of the column gap so its padding preserves the content width.
	A canvas without a bounded parent, such as an embedded specimen, keeps its natural height.
-->
<div
	class={cn(
		"@container/canvas min-w-0 flex-1",
		(fill || hasContext) && "min-h-0",
		fill && "flex flex-col",
		className
	)}
>
	<div
		class={cn(
			"flex w-full max-w-6xl flex-col gap-6",
			fill && "min-h-0 flex-1",
			padded && "p-(--page-inset)",
			hasContext &&
				"@min-[1000px]/canvas:grid @min-[1000px]/canvas:h-full @min-[1000px]/canvas:grid-cols-[minmax(0,1fr)_320px] @min-[1000px]/canvas:grid-rows-[minmax(0,1fr)] @min-[1000px]/canvas:items-start"
		)}
	>
		<div
			class={cn(
				"flex min-w-0 flex-col gap-8",
				fill && "min-h-0 flex-1",
				hasContext &&
					"@min-[1000px]/canvas:h-full @min-[1000px]/canvas:-me-2 @min-[1000px]/canvas:pe-2 @min-[1000px]/canvas:overflow-y-auto @min-[1000px]/canvas:[scrollbar-width:thin] @min-[1000px]/canvas:*:shrink-0"
			)}
		>
			{@render children()}
		</div>
		{#if hasContext && context}
			<Panel
				as="aside"
				aria-label={contextLabel}
				padding="none"
				class="flex min-h-0 min-w-0 flex-col p-2 @min-[1000px]/canvas:max-h-full"
			>
				<div
					class="flex min-h-0 flex-col gap-5 p-2 @min-[1000px]/canvas:overflow-y-auto @min-[1000px]/canvas:[scrollbar-width:thin] @min-[1000px]/canvas:*:shrink-0"
				>
					{@render context()}
				</div>
			</Panel>
		{/if}
	</div>
</div>
