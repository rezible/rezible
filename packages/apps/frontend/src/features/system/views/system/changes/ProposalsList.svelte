<script lang="ts">
	import { listChangeProposalsOptions } from "$lib/api";
	import Panel from "$components/common/panel/Panel.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
	import * as ToggleGroup from "$components/ui/toggle-group";
	import { Badge } from "$components/ui/badge";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import {
		linkCountLabel,
		proposalStateFilters,
		proposalStateLabel,
		type ChangeSelection,
		type ProposalStateFilter,
	} from "./labels";

	type Props = { onSelect: (selection: ChangeSelection) => void };
	const { onSelect }: Props = $props();

	let stateFilter = $state<ProposalStateFilter>("all");

	const paginated = createPaginatedQuery({
		source: "local",
		queryOptions: (pagination) =>
			listChangeProposalsOptions({
				query: { ...pagination, state: stateFilter === "all" ? undefined : stateFilter },
			}),
		resetWhen: () => stateFilter,
		keepPreviousQueryData: false,
	});
	const query = $derived(paginated.query);
</script>

<div class="flex flex-col gap-3">
	<ToggleGroup.Root
		type="single"
		variant="outline"
		bind:value={() => stateFilter, (value) => (stateFilter = (value || "all") as ProposalStateFilter)}
		aria-label="Proposal state"
	>
		{#each proposalStateFilters as option (option.value)}
			<ToggleGroup.Item value={option.value}>{option.label}</ToggleGroup.Item>
		{/each}
	</ToggleGroup.Root>
	<LoadingQueryWrapper {query} feedbackOnly />
	<PaginatedQueryListBox {...paginated}>
		{#if query.data}
			{#each query.data.data as proposal (proposal.id)}
				{@const attrs = proposal.attributes}
				<Panel padding="none" class="flex flex-col gap-1 px-4 py-3 text-sm">
					<div class="flex flex-wrap items-center gap-2">
						<Badge variant="secondary">{proposalStateLabel(attrs)}</Badge>
						<button
							type="button"
							class="text-left font-medium hover:underline"
							onclick={() => onSelect({ kind: "proposal", id: proposal.id })}
						>
							#{attrs.number}
							{attrs.title}
						</button>
					</div>
					<div class="flex flex-wrap gap-x-3 text-muted-foreground">
						<span>{attrs.repositoryName}</span>
						<span>{attrs.author}</span>
						<span>{attrs.headRef} → {attrs.baseRef}</span>
						<span>Updated <Timestamp value={attrs.updatedAt} style="compact" /></span>
						<span>{linkCountLabel(attrs.linkCount, "runtime change")}</span>
						{#if attrs.externalUrl}
							<a
								class="hover:underline"
								href={attrs.externalUrl}
								target="_blank"
								rel="noreferrer"
							>
								Source
							</a>
						{/if}
					</div>
				</Panel>
			{:else}
				<p class="p-6 text-sm text-muted-foreground">No matching proposals.</p>
			{/each}
		{/if}
	</PaginatedQueryListBox>
</div>
