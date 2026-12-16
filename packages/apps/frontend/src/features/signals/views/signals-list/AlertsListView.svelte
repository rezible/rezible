<script lang="ts">
	import RowList from "$components/common/row-list/RowList.svelte";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import SearchInput from "$components/forms/search-input/SearchInput.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import IntegrationsLink from "$components/common/integrations-link/IntegrationsLink.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import FilterSelect from "$components/forms/filter-select/FilterSelect.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import { attentionFilterOptions, initSignalsListViewController } from "./controller.svelte";
	import SignalRow from "./SignalRow.svelte";

	const controller = initSignalsListViewController();
	registerPageDescriptor(() => ({ title: "Signals" }));
</script>

{#snippet filters()}
	<SearchInput
		value={controller.filters.values.search}
		oninput={(search) => controller.filters.update({ search })}
	/>
	<FilterSelect
		id="signal-attention-filter"
		label="Attention"
		options={attentionFilterOptions}
		value={controller.filters.values.attention}
		onchange={(attention) => controller.filters.update({ attention })}
	/>
{/snippet}

<FilterPage {filters} activeFilters={controller.filters.activeCount} onclear={controller.filters.clear}>
	<PaginatedQueryListBox {...controller.paginatedAlertsQuery}>
		<LoadingQueryWrapper
			query={controller.query}
			feedback="quiet"
			isEmpty={(definitions) => definitions.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading signals" />
			{/snippet}
			{#snippet empty()}
				<FilteredListEmpty filters={controller.filters} noun="signals">
					<EmptyState
						variant="panel"
						message="No signals yet."
						detail="Signals are the alerts that connected alert sources send."
					>
						{#snippet actions()}
							<IntegrationsLink />
						{/snippet}
					</EmptyState>
				</FilteredListEmpty>
			{/snippet}
			{#snippet view(definitions)}
				<RowList>
					{#each definitions as definition (definition.id)}
						<SignalRow {definition} />
					{/each}
				</RowList>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
