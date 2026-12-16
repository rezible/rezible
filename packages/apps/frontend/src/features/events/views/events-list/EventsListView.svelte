<script lang="ts">
	import RowList from "$components/common/row-list/RowList.svelte";
	import { resolve } from "$app/paths";
	import type { Event } from "$lib/api";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { formatTime } from "$lib/time";
	import { Button } from "$components/ui/button";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import EventFilters from "$features/events/components/event-filters/EventFilters.svelte";
	import EventRow from "$features/events/components/event-row/EventRow.svelte";
	import { eventRowPresentation } from "$features/events/lib/presentation";
	import { initEventsListController } from "./controller.svelte";
	import EventProjectionDetails from "./EventProjectionDetails.svelte";

	const controller = initEventsListController();
	registerPageDescriptor(() => ({ title: "Events" }));
</script>

{#snippet filters()}
	<EventFilters filters={controller.filters.values} onchange={controller.filters.update} />
{/snippet}

{#snippet eventDetails(event: Event)}
	{@const failure = event.attributes.failure}
	<div class="mb-3 grid gap-2 text-xs text-muted-foreground sm:grid-cols-2">
		<div>
			<span class="font-medium text-foreground">Occurred</span>
			<span class="ml-2">{formatTime(event.attributes.occurredAt)}</span>
		</div>
		<div class="min-w-0">
			<span class="font-medium text-foreground">Event ID</span>
			<span class="ml-2 break-all">{event.id}</span>
		</div>
	</div>

	{#if failure}
		<div class="mb-3 rounded-md border border-destructive/40 p-3 text-sm">
			<div class="font-medium text-destructive">Failed {formatTime(failure.failedAt)}</div>
			<div class="mt-1 text-muted-foreground">{failure.reason}</div>
		</div>
	{/if}

	<EventProjectionDetails projection={event.attributes.projection} />

	<div class="mt-3">
		<Button href={resolve("/events/[id]", { id: event.id })} variant="outline" size="sm">
			Open event
		</Button>
	</div>
{/snippet}

<FilterPage {filters} activeFilters={controller.filters.activeCount} onclear={controller.filters.clear}>
	<PaginatedQueryListBox {...controller.paginatedEventsQuery}>
		<LoadingQueryWrapper
			query={controller.query}
			feedback="quiet"
			isEmpty={(events) => events.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading events" />
			{/snippet}
			{#snippet empty()}
				<FilteredListEmpty filters={controller.filters} noun="events">
					<EmptyState variant="panel" message="No events yet." />
				</FilteredListEmpty>
			{/snippet}
			{#snippet view(events)}
				<RowList>
					{#each events as event (event.id)}
						{#snippet details()}
							{@render eventDetails(event)}
						{/snippet}
						<EventRow row={eventRowPresentation(event)} {details} />
					{/each}
				</RowList>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
