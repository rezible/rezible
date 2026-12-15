<script lang="ts">
	import type { Snippet } from "svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import { Button } from "$components/ui/button";

	type Props = {
		/** A list's `ListFilters`. */
		filters: { committedActive: boolean; clear: () => void };
		/** Plural noun for the listed records, such as "incidents". */
		noun: string;
		/** Shown when the list is empty without any filter applied. */
		children: Snippet;
	};

	const { filters, noun, children }: Props = $props();
</script>

{#if filters.committedActive}
	<EmptyState message="No {noun} match these filters.">
		{#snippet actions()}
			<Button variant="link" size="inline" onclick={filters.clear}>Clear filters</Button>
		{/snippet}
	</EmptyState>
{:else}
	{@render children()}
{/if}
