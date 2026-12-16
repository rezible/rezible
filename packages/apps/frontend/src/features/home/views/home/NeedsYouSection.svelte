<script lang="ts">
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import type { HomeInboxRow } from "./model";
	import { useHomeController } from "./controller.svelte";

	const controller = useHomeController();
	const rows = $derived(controller.inboxRows);
	const count = $derived(controller.inboxCount);
</script>

{#snippet headingActions()}
	{#if controller.inboxMore}
		<span class="text-xs text-muted-foreground">Showing the first {count}</span>
	{/if}
{/snippet}

{#snippet aside(row: HomeInboxRow)}
	<Timestamp value={row.occurredAt} style="compact" />
{/snippet}

<section aria-labelledby="home-needs-you" class="flex min-w-0 flex-col gap-3">
	<SectionHeading id="home-needs-you" title="Needs you" {count} actions={headingActions} />
	<LoadingQueryWrapper
		query={controller.inboxQuery}
		feedback="quiet"
		isEmpty={(items) => items.length === 0}
	>
		{#snippet loading()}
			<ListSkeleton label="Loading items that need you" />
		{/snippet}
		{#snippet error()}
			<span>Could not load items that need you.</span>
		{/snippet}
		{#snippet empty()}
			<p class="text-sm text-muted-foreground">Nothing is waiting on you.</p>
		{/snippet}
		{#snippet view()}
			<RowList label="Needs you">
				{#each rows as row (row.id)}
					{#snippet rowAside()}
						{@render aside(row)}
					{/snippet}
					<ListRow
						title={row.title}
						href={row.href}
						actionLabel={row.actionLabel}
						summary={row.reason}
						status={row.kind}
						aside={rowAside}
					/>
				{/each}
			</RowList>
		{/snippet}
	</LoadingQueryWrapper>
</section>
