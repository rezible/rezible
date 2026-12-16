<script lang="ts">
	import RowList from "$components/common/row-list/RowList.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import FilterSelect from "$components/forms/filter-select/FilterSelect.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import ConfirmProposalDialog from "./confirm-proposal-dialog/ConfirmProposalDialog.svelte";
	import { initMatchesController, matchStatusOptions } from "./controller.svelte";
	import ProposalCard from "./proposal-card/ProposalCard.svelte";

	const controller = initMatchesController();
</script>

{#snippet filters()}
	<FilterSelect
		id="matches-status-filter"
		label="Status"
		options={matchStatusOptions}
		value={controller.filters.values.status}
		onchange={(status) => controller.filters.update({ status })}
	/>
{/snippet}

<FilterPage {filters} activeFilters={controller.filters.activeCount} onclear={controller.filters.clear}>
	<PaginatedQueryListBox {...controller.proposals}>
		{#if controller.focusedProposalId}
			<LoadingQueryWrapper query={controller.focusedProposalQuery} feedback="quiet">
				{#snippet view()}
					{#if controller.focusedProposal}
						<section class="mb-3 flex flex-col gap-1.5" aria-labelledby="linked-match-heading">
							<h2 id="linked-match-heading" class="region-label">Linked match</h2>
							<RowList label="Linked match">
								<ProposalCard proposal={controller.focusedProposal} />
							</RowList>
						</section>
					{/if}
				{/snippet}
			</LoadingQueryWrapper>
		{/if}
		<LoadingQueryWrapper
			query={controller.proposalsQuery}
			feedback="quiet"
			isEmpty={() => controller.proposalViews.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading proposed matches" />
			{/snippet}
			{#snippet empty()}
				<FilteredListEmpty filters={controller.filters} noun="matches">
					<EmptyState variant="panel" message="No proposed matches to review." />
				</FilteredListEmpty>
			{/snippet}
			{#snippet view()}
				<RowList label="Proposed matches">
					{#each controller.proposalViews as proposal (proposal.id)}
						<ProposalCard {proposal} />
					{/each}
				</RowList>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>

<ConfirmProposalDialog />
