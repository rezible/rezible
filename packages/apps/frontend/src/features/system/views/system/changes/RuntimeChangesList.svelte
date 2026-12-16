<script lang="ts">
	import { listRuntimeChangesOptions } from "$lib/api";
	import Panel from "$components/common/panel/Panel.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
	import { Badge } from "$components/ui/badge";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { linkCountLabel, runtimeChangePlace, type ChangeSelection } from "./labels";

	type Props = { onSelect: (selection: ChangeSelection) => void };
	const { onSelect }: Props = $props();

	const paginated = createPaginatedQuery({
		source: "local",
		queryOptions: (pagination) => listRuntimeChangesOptions({ query: pagination }),
	});
	const query = $derived(paginated.query);
</script>

<div class="flex flex-col gap-3">
	<LoadingQueryWrapper {query} feedbackOnly />
	<PaginatedQueryListBox {...paginated}>
		{#if query.data}
			{#each query.data.data as change (change.id)}
				{@const attrs = change.attributes}
				<Panel padding="none" class="flex flex-col gap-1 px-4 py-3 text-sm">
					<div class="flex flex-wrap items-center gap-2">
						<Badge variant="secondary" class="capitalize">{attrs.kind}</Badge>
						{#if attrs.deployment}
							<Badge variant="outline" class="capitalize">
								{attrs.deployment.rolloutStatus}
							</Badge>
						{/if}
						<span class="font-medium">
							{attrs.subjects.map((subject) => subject.displayName).join(", ") ||
								"Unnamed subject"}
						</span>
					</div>
					<div class="flex flex-wrap gap-x-3 text-muted-foreground">
						<span>{runtimeChangePlace(attrs)}</span>
						<Timestamp value={attrs.occurredAt} style="compact" />
						{#if attrs.deployment?.versionLabel}
							<span>{attrs.deployment.versionLabel}</span>
						{:else if attrs.deployment?.revisionSha}
							<span class="font-mono">{attrs.deployment.revisionSha.slice(0, 7)}</span>
						{/if}
						{#if attrs.deployment?.revertsChangePointId}
							<span>Rollback</span>
						{/if}
						<span>{linkCountLabel(attrs.linkCount, "proposal")}</span>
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
				<p class="p-6 text-sm text-muted-foreground">No runtime changes recorded.</p>
			{/each}
		{/if}
	</PaginatedQueryListBox>
</div>
