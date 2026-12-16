<script lang="ts">
	import RowList from "$components/common/row-list/RowList.svelte";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { initSituationsListController } from "./controller.svelte";
	import Filters from "$features/situations/components/situation-filters/SituationFilters.svelte";
	import Row from "$features/situations/components/situation-row/SituationRow.svelte";
	import ReportSituationDialog from "$features/situations/components/report-situation-dialog";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import IntegrationsLink from "$components/common/integrations-link/IntegrationsLink.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";

	const controller = initSituationsListController();

	registerPageDescriptor(() => ({ title: "Situations", pageActions: actions }));
</script>

{#snippet actions()}
	<ReportSituationDialog />
{/snippet}

{#snippet filters()}
	<Filters filters={controller.filters.values} onchange={controller.filters.update} />
{/snippet}

<FilterPage {filters} activeFilters={controller.filters.activeCount} onclear={controller.filters.clear}>
	<PaginatedQueryListBox {...controller.paginatedSituationsQuery}>
		<LoadingQueryWrapper
			query={controller.query}
			feedback="quiet"
			isEmpty={(situations) => situations.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading situations" />
			{/snippet}
			{#snippet empty()}
				<FilteredListEmpty filters={controller.filters} noun="situations">
					<EmptyState
						variant="panel"
						message="No situations."
						detail="Situations open from the alerts that connected alert sources send, or when someone reports one."
					>
						{#snippet actions()}
							<IntegrationsLink />
						{/snippet}
					</EmptyState>
				</FilteredListEmpty>
			{/snippet}
			{#snippet view(situations)}
				<RowList>
					{#each situations as situation (situation.id)}
						<Row {situation} now={controller.now} />
					{/each}
				</RowList>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
