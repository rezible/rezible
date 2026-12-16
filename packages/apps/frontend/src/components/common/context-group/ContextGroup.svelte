<script lang="ts">
	import type { Snippet } from "svelte";
	import { cn } from "$lib/utils";

	type Props = {
		title: string;
		/** Heading id for the section's aria-labelledby. Generated when omitted. */
		id?: string;
		/** Use 3 where the card sits under a page's own `h2`, as in design-system specimens. */
		level?: 2 | 3;
		/** Compact actions beside the heading, such as a link button. */
		actions?: Snippet;
		children: Snippet;
		class?: string;
	};

	const { title, id, level = 2, actions, children, class: className }: Props = $props();

	const generatedId = $props.id();
	const headingId = $derived(id ?? generatedId);
</script>

<!-- One group of a detail page's context card. Every group after the first is set off by a hairline. -->
<section
	aria-labelledby={headingId}
	class={cn("flex flex-col gap-3 not-first:border-t not-first:pt-5", className)}
>
	{#if actions}
		<div class="flex items-center justify-between gap-2">
			<svelte:element this={`h${level}`} id={headingId} class="region-label">{title}</svelte:element>
			{@render actions()}
		</div>
	{:else}
		<svelte:element this={`h${level}`} id={headingId} class="region-label">{title}</svelte:element>
	{/if}
	{@render children()}
</section>
