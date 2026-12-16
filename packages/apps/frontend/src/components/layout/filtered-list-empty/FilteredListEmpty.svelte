<script lang="ts">
	import type { Snippet } from "svelte";
	import RiFilter3Line from "remixicon-svelte/icons/filter-3-line";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import { Button } from "$components/ui/button";

	type Props = {
		/** A list's `ListFilters`. */
		filters: { committedActive: boolean; clear: () => void };
		/** Plural noun for the listed records, such as "incidents". */
		noun: string;
		/** Shown when the list is empty without any filter applied. */
		children: Snippet;
		class?: string;
	};

	const { filters, noun, children, class: className }: Props = $props();
</script>

{#if filters.committedActive}
	<EmptyState
		variant="panel"
		icon={RiFilter3Line}
		message="No {noun} match these filters."
		detail="Try adjusting or clearing your active filters."
		class={className}
	>
		{#snippet actions()}
			<Button variant="outline" size="sm" onclick={filters.clear}>Clear filters</Button>
		{/snippet}
	</EmptyState>
{:else}
	{@render children()}
{/if}
