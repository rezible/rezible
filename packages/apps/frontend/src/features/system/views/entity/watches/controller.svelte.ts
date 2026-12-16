import { getWatchOptions, listWatchesOptions } from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { createQuery } from "@tanstack/svelte-query";
import { watch, type Getter } from "runed";

// The number of watches a definition shows at a time.
const watchesPageSize = 10;

// A page of a definition's watches, reset to the first page when the definition changes.
function createWatchesPage(definitionId: Getter<string>) {
	return createPaginatedQuery({
		source: "local",
		resetWhen: definitionId,
		queryOptions: (pagination) =>
			listWatchesOptions({
				query: {
					autoWatchDefinitionId: definitionId(),
					page: pagination.page,
					pageSize: watchesPageSize,
				},
			}),
	});
}

// A definition's watches, and the one opened for its check results.
export class WatchesController {
	private watchesPage: ReturnType<typeof createWatchesPage>;
	watchesQuery: ReturnType<typeof createWatchesPage>["query"];
	page: number;
	lastPage: number;

	constructor(definitionId: Getter<string>) {
		this.watchesPage = createWatchesPage(definitionId);
		this.watchesQuery = $derived(this.watchesPage.query);
		this.page = $derived(this.watchesPage.paginator.page);
		this.lastPage = $derived.by(() => {
			const total = this.watchesQuery.data?.pagination.total ?? 0;
			return Math.max(1, Math.ceil(total / watchesPageSize));
		});
		watch(
			definitionId,
			() => {
				this.openId = undefined;
			},
			{ lazy: true }
		);
	}

	openId = $state<string>();

	private detailQuery = createQuery(() => ({
		...getWatchOptions({ path: { id: this.openId ?? "" } }),
		enabled: this.openId !== undefined,
	}));
	openWatchQuery = $derived(this.detailQuery);

	toggle = (id: string) => {
		if (this.openId === id) {
			this.openId = undefined;
			return;
		}
		this.openId = id;
	};

	previousPage = () => {
		this.watchesPage.paginator.setPage(this.page - 1);
	};

	nextPage = () => {
		this.watchesPage.paginator.setPage(this.page + 1);
	};
}
