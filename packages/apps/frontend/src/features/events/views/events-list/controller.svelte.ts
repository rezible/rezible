import { Context } from "runed";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { ListFilters } from "$lib/list-filters.svelte";
import { eventFilterSchema, filteredEventsOptions } from "$features/events/lib/filters";

class EventsListController {
	filters = new ListFilters(eventFilterSchema);

	paginatedEventsQuery = createPaginatedQuery({
		queryOptions: (pagination) =>
			filteredEventsOptions(this.filters.committed, { ...pagination, withProjection: true }),
	});

	query = $derived(this.paginatedEventsQuery.query);
}

const ctx = new Context<EventsListController>("EventsListController");
export const initEventsListController = () => ctx.set(new EventsListController());
export const useEventsListController = () => ctx.get();
