<script lang="ts">
	import RowList from "$components/common/row-list/RowList.svelte";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { initIncidentsListViewController } from "./controller.svelte";
	import Filters from "$features/incidents/components/incident-filters/IncidentFilters.svelte";
	import Row from "$features/incidents/components/incident-row/IncidentRow.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import IntegrationsLink from "$components/common/integrations-link/IntegrationsLink.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import PageActions from "./PageActions.svelte";

	const controller = initIncidentsListViewController();
	registerPageDescriptor(() => ({ title: "Incidents", pageActions: actions }));
</script>

{#snippet actions()}
	<PageActions />
{/snippet}

{#snippet filters()}
	<Filters
		filters={controller.filters.values}
		onchange={controller.filters.update}
		severityOptions={controller.severityOptions}
	/>
{/snippet}

<FilterPage {filters} activeFilters={controller.filters.activeCount} onclear={controller.filters.clear}>
	<PaginatedQueryListBox {...controller.paginatedIncidentsQuery}>
		<LoadingQueryWrapper
			query={controller.query}
			feedback="quiet"
			isEmpty={(incidents) => incidents.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading incidents" />
			{/snippet}
			{#snippet empty()}
				<FilteredListEmpty filters={controller.filters} noun="incidents">
					{#if controller.canDeclare}
						<EmptyState
							variant="panel"
							message="No incidents yet."
							detail="Declare one from this page, or connect a chat integration to declare them from chat."
						>
							{#snippet actions()}
								<IntegrationsLink />
							{/snippet}
						</EmptyState>
					{:else}
						<EmptyState variant="panel" message="No incidents have been recorded yet." />
					{/if}
				</FilteredListEmpty>
			{/snippet}
			{#snippet view(incidents)}
				<RowList>
					{#each incidents as incident (incident.id)}
						<Row {incident} />
					{/each}
				</RowList>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
