import { Context } from "runed";
import { listSituationsOptions } from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { ListFilters } from "$lib/list-filters.svelte";
import { situationFilterSchema, situationQueryFilters } from "$features/situations/lib/filters";

class SituationsListController {
	filters = new ListFilters(situationFilterSchema, { debounce: ["search"] });

	paginatedSituationsQuery = createPaginatedQuery({
		queryOptions: (pagination) =>
			listSituationsOptions({
				query: { ...situationQueryFilters(this.filters.committed), ...pagination },
			}),
		// Rows from another status must never show under the selected one while it loads.
		keepPreviousQueryData: false,
	});

	query = $derived(this.paginatedSituationsQuery.query);

	/** Render time for the long-running marker, refreshed with each fetch. */
	now = $derived.by(() => {
		void this.query.dataUpdatedAt;
		return Date.now();
	});
}

const ctx = new Context<SituationsListController>("SituationsListController");
export const initSituationsListController = () => ctx.set(new SituationsListController());
export const useSituationsListController = () => ctx.get();
