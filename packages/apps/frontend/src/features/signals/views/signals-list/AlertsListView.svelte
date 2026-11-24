<script lang="ts">
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { Button } from "$components/ui/button";
	import SearchInput from "$components/forms/search-input/SearchInput.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import IntegrationsLink from "$components/common/integrations-link/IntegrationsLink.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import FilterOptions from "$components/forms/filter-options/FilterOptions.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import { initSignalsListViewController } from "./controller.svelte";
	import SignalRow from "./SignalRow.svelte";

	const controller = initSignalsListViewController();
	registerPageDescriptor(() => ({ title: "Signals" }));
</script>

{#snippet filters()}
	<SearchInput value={controller.filters.search} oninput={controller.setSearch} />
	<FilterOptions
		label="Attention"
		options={controller.attentionOptions}
		value={controller.filters.attention}
		onchange={controller.setAttention}
	/>
{/snippet}

<FilterPage
	{filters}
	title="Signals"
	count={controller.total}
	updating={controller.query.isFetching}
	activeFilters={controller.activeFilterCount}
	onclear={controller.resetFilters}
>
	<PaginatedQueryListBox {...controller.paginatedAlertsQuery} showUpdating={false}>
		<LoadingQueryWrapper
			query={controller.query}
			feedback="quiet"
			isEmpty={(definitions) => definitions.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading signals" />
			{/snippet}
			{#snippet empty()}
				{#if controller.activeFilterCount > 0}
					<EmptyState message="No signals match these filters.">
						{#snippet actions()}
							<Button variant="link" size="inline" onclick={controller.resetFilters}>
								Clear filters
							</Button>
						{/snippet}
					</EmptyState>
				{:else}
					<EmptyState
						message="No signals yet."
						detail="Signals are the alerts that connected alert sources send."
					>
						{#snippet actions()}
							<IntegrationsLink />
						{/snippet}
					</EmptyState>
				{/if}
			{/snippet}
			{#snippet view(definitions)}
				<ul class="divide-y overflow-hidden rounded-lg border bg-card">
					{#each definitions as definition (definition.id)}
						<SignalRow {definition} />
					{/each}
				</ul>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
