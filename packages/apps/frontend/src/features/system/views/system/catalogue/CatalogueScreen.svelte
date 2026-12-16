<script lang="ts">
	import RowList from "$components/common/row-list/RowList.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import IntegrationsLink from "$components/common/integrations-link/IntegrationsLink.svelte";
	import FilterMultiSelect from "$components/forms/filter-multi-select/FilterMultiSelect.svelte";
	import FilterSelect from "$components/forms/filter-select/FilterSelect.svelte";
	import SearchInput from "$components/forms/search-input/SearchInput.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import { entityCategoryOptions } from "$features/system/lib/catalogue/categories";
	import { entityStatusOptions, initCatalogueController } from "./controller.svelte";
	import EntityRow from "./entity-row/EntityRow.svelte";

	const controller = initCatalogueController();
</script>

{#snippet filters()}
	<SearchInput
		id="catalogue-search"
		value={controller.filters.values.search}
		oninput={(search) => controller.filters.update({ search })}
	/>
	<FilterMultiSelect
		id="catalogue-category-filter"
		label="Category"
		noun="categories"
		options={entityCategoryOptions}
		value={controller.selectedCategories}
		onchange={controller.setCategories}
	/>
	<FilterSelect
		id="catalogue-status-filter"
		label="Status"
		options={entityStatusOptions}
		value={controller.filters.values.status}
		onchange={(status) => controller.filters.update({ status })}
	/>
{/snippet}

<FilterPage {filters} activeFilters={controller.filters.activeCount} onclear={controller.filters.clear}>
	<PaginatedQueryListBox {...controller.entities}>
		<LoadingQueryWrapper
			query={controller.entitiesQuery}
			feedback="quiet"
			isEmpty={(entities) => entities.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading the catalogue" />
			{/snippet}
			{#snippet empty()}
				<FilteredListEmpty filters={controller.filters} noun="entities">
					<EmptyState
						variant="panel"
						message="The catalogue is empty."
						detail="Services, infrastructure and teams come from connected integrations."
					>
						{#snippet actions()}
							<IntegrationsLink />
						{/snippet}
					</EmptyState>
				</FilteredListEmpty>
			{/snippet}
			{#snippet view()}
				<RowList>
					{#each controller.entityRows as entity (entity.id)}
						<EntityRow {entity} />
					{/each}
				</RowList>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
