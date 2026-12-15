<script lang="ts">
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import IntegrationsLink from "$components/common/integrations-link/IntegrationsLink.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import FilterSelect from "$components/forms/filter-select/FilterSelect.svelte";
	import SearchInput from "$components/forms/search-input/SearchInput.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import { Label } from "$components/ui/label";
	import { Switch } from "$components/ui/switch";
	import ConfirmProposalDialog from "./confirm-proposal-dialog/ConfirmProposalDialog.svelte";
	import { catalogueTabOptions, initCatalogueController } from "./controller.svelte";
	import EntityRow from "./entity-row/EntityRow.svelte";
	import ProposalCard from "./proposal-card/ProposalCard.svelte";

	const controller = initCatalogueController();

	// Bring a newly linked proposal into view once it loads.
	let linkedSection = $state<HTMLElement>();
	let scrolledToProposalId: string | undefined;
	$effect(() => {
		const proposalId = controller.focusedProposalId;
		if (!proposalId || !controller.focusedProposal || !linkedSection) {
			return;
		}
		if (scrolledToProposalId === proposalId) {
			return;
		}
		scrolledToProposalId = proposalId;
		linkedSection.scrollIntoView({ block: "start" });
	});
</script>

{#snippet filters()}
	<SearchInput
		id="catalogue-search"
		value={controller.filters.values.search}
		oninput={(search) => controller.filters.update({ search })}
	/>
	<FilterSelect
		id="catalogue-view-filter"
		label="Catalogue"
		options={catalogueTabOptions}
		value={controller.filters.values.tab}
		onchange={(tab) => controller.filters.update({ tab })}
	/>
{/snippet}

{#snippet moreProposals(shown: number, total: number)}
	{#if total > shown}
		<p class="text-xs text-muted-foreground">Showing {shown} of {total}, newest first.</p>
	{/if}
{/snippet}

<FilterPage {filters} activeFilters={controller.filters.activeCount} onclear={controller.filters.clear}>
	<div class="flex flex-col gap-6">
		{#if controller.focusedProposalId}
			<section bind:this={linkedSection} class="space-y-2" aria-labelledby="focused-proposal-heading">
				<SectionHeading id="focused-proposal-heading" title="Linked match" />
				<LoadingQueryWrapper query={controller.focusedProposalQuery}>
					{#snippet view()}
						{#if controller.focusedProposal}
							<ProposalCard proposal={controller.focusedProposal} />
						{/if}
					{/snippet}
				</LoadingQueryWrapper>
			</section>
		{/if}

		<section class="space-y-2" aria-labelledby="proposed-matches-heading">
			<SectionHeading id="proposed-matches-heading" title="Proposed matches">
				{#snippet actions()}
					<div class="flex items-center gap-2">
						<Switch id="show-rejected" bind:checked={controller.showRejected} />
						<Label for="show-rejected" class="text-xs">Show rejected</Label>
					</div>
				{/snippet}
			</SectionHeading>

			<LoadingQueryWrapper
				query={controller.pendingQuery}
				isEmpty={(proposals) => proposals.length === 0}
			>
				{#snippet empty()}
					<p class="text-sm text-muted-foreground">No proposed matches.</p>
				{/snippet}
				{#snippet view()}
					<div class="space-y-3">
						{#each controller.pendingViews as proposal (proposal.id)}
							<ProposalCard {proposal} />
						{/each}
						{@render moreProposals(controller.pendingViews.length, controller.pendingTotal)}
					</div>
				{/snippet}
			</LoadingQueryWrapper>

			{#if controller.showRejected}
				<SectionHeading id="rejected-matches-heading" title="Rejected" level={3} class="pt-2" />
				<LoadingQueryWrapper
					query={controller.rejectedQuery}
					isEmpty={(proposals) => proposals.length === 0}
				>
					{#snippet empty()}
						<p class="text-sm text-muted-foreground">No rejected matches.</p>
					{/snippet}
					{#snippet view()}
						<div class="space-y-3">
							{#each controller.rejectedViews as proposal (proposal.id)}
								<ProposalCard {proposal} />
							{/each}
							{@render moreProposals(controller.rejectedViews.length, controller.rejectedTotal)}
						</div>
					{/snippet}
				</LoadingQueryWrapper>
			{/if}
		</section>

		<section class="flex flex-col gap-2" aria-label="Catalogue entities">
			<LoadingQueryWrapper
				query={controller.entitiesQuery}
				isEmpty={(entities) => entities.length === 0}
			>
				{#snippet loading()}
					<ListSkeleton label="Loading the catalogue" />
				{/snippet}
				{#snippet empty()}
					<FilteredListEmpty filters={controller.filters} noun="entities">
						<EmptyState
							message="No services yet."
							detail="Services come from connected integrations."
						>
							{#snippet actions()}
								<IntegrationsLink />
							{/snippet}
						</EmptyState>
					</FilteredListEmpty>
				{/snippet}
				{#snippet view()}
					<PaginatedQueryListBox {...controller.entities}>
						<ul class="divide-y rounded-lg border bg-card">
							{#each controller.entityRows as entity (entity.id)}
								<EntityRow {entity} />
							{/each}
						</ul>
					</PaginatedQueryListBox>
				{/snippet}
			</LoadingQueryWrapper>
		</section>
	</div>
</FilterPage>

<ConfirmProposalDialog />
