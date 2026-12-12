<script lang="ts">
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { initIncidentsListViewController } from "./controller.svelte";
	import Filters from "$features/incidents/components/incident-filters/IncidentFilters.svelte";
	import Row from "$features/incidents/components/incident-row/IncidentRow.svelte";
	import { Button } from "$components/ui/button";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import IntegrationsLink from "$components/common/integrations-link/IntegrationsLink.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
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
		filters={controller.filters}
		onchange={controller.setFilters}
		statusOptions={controller.statusOptions}
		severityOptions={controller.severityOptions}
	/>
{/snippet}

<FilterPage
	{filters}
	title="Incidents"
	count={controller.total}
	updating={controller.query.isFetching}
	activeFilters={controller.activeFilterCount}
	onclear={controller.resetFilters}
>
	<PaginatedQueryListBox {...controller.paginatedIncidentsQuery} showUpdating={false}>
		<LoadingQueryWrapper
			query={controller.query}
			feedback="quiet"
			isEmpty={(incidents) => incidents.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading incidents" />
			{/snippet}
			{#snippet empty()}
				{#if controller.activeFilterCount > 0}
					<EmptyState message="No incidents match these filters.">
						{#snippet actions()}
							<Button variant="link" size="inline" onclick={controller.resetFilters}>
								Clear filters
							</Button>
						{/snippet}
					</EmptyState>
				{:else if controller.canDeclare}
					<EmptyState
						message="No incidents yet."
						detail="Declare one from this page, or connect a chat integration to declare them from chat."
					>
						{#snippet actions()}
							<IntegrationsLink />
						{/snippet}
					</EmptyState>
				{:else}
					<EmptyState message="No incidents have been recorded yet." />
				{/if}
			{/snippet}
			{#snippet view(incidents)}
				<ul class="divide-y overflow-hidden rounded-lg border bg-card">
					{#each incidents as incident (incident.id)}
						<Row {incident} />
					{/each}
				</ul>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
