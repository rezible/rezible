<script lang="ts">
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import EventRow from "$features/events/components/event-row/EventRow.svelte";
	import { AlertEventsViewController } from "./alertEventsViewController.svelte";

	const events = new AlertEventsViewController();
</script>

<PageCanvas>
	<LoadingQueryWrapper query={events.query} feedbackOnly />
	<PaginatedQueryListBox {...events.paginatedEventsQuery}>
		{#if events.rows}
			<RowList label="Signal activity">
				{#each events.rows as row (row.id)}
					<EventRow {row} />
				{:else}
					<li class="p-6 text-sm text-muted-foreground">No recent activity.</li>
				{/each}
			</RowList>
		{/if}
	</PaginatedQueryListBox>
</PageCanvas>
