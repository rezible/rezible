<script lang="ts">
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { initSituationsListController } from "./controller.svelte";
	import Filters from "$features/situations/components/situation-filters/SituationFilters.svelte";
	import Row from "$features/situations/components/situation-row/SituationRow.svelte";
	import ReportSituationDialog from "$features/situations/components/report-situation-dialog";
	import { Button } from "$components/ui/button";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import IntegrationsLink from "$components/common/integrations-link/IntegrationsLink.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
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
	<Filters
		filters={controller.filters}
		onchange={controller.setFilters}
		statusOptions={controller.statusOptions}
	/>
{/snippet}

<FilterPage
	{filters}
	title={`${controller.activeStatus.label} situations`}
	count={controller.total}
	updating={controller.query.isFetching}
	activeFilters={controller.activeFilterCount}
	onclear={controller.clearSearch}
>
	<PaginatedQueryListBox {...controller.paginatedSituationsQuery} showUpdating={false}>
		<LoadingQueryWrapper
			query={controller.query}
			feedback="quiet"
			isEmpty={(situations) => situations.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading situations" />
			{/snippet}
			{#snippet empty()}
				{#if controller.activeFilterCount > 0}
					<EmptyState
						message="No {controller.activeStatus.label.toLowerCase()} situations match this search."
					>
						{#snippet actions()}
							<Button variant="link" size="inline" onclick={controller.clearSearch}>
								Clear search
							</Button>
						{/snippet}
					</EmptyState>
				{:else}
					<EmptyState
						message={controller.activeStatus.emptyMessage}
						detail="Situations open from the alerts that connected alert sources send, or when someone reports one."
					>
						{#snippet actions()}
							<IntegrationsLink />
						{/snippet}
					</EmptyState>
				{/if}
			{/snippet}
			{#snippet view(situations)}
				<ul class="divide-y overflow-hidden rounded-lg border bg-card">
					{#each situations as situation (situation.id)}
						<Row {situation} now={controller.now} />
					{/each}
				</ul>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
