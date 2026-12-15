import { Context } from "runed";
import { z } from "zod";
import { listAlertsOptions } from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { ListFilters } from "$lib/list-filters.svelte";
import { attentionLevelOptions, type AttentionLevel } from "$features/signals/lib/attention";

type AttentionFilter = AttentionLevel | "any";

const signalFilterSchema = z.object({
	search: z.string().default("").catch(""),
	attention: z.enum(["any", "default", "watch_only", "join_only"]).default("any").catch("any"),
});

export const attentionFilterOptions: { value: AttentionFilter; label: string }[] = [
	{ value: "any", label: "All" },
	...attentionLevelOptions.map((option) => ({ value: option.value, label: option.label })),
];

function attentionQuery(attention: AttentionFilter) {
	if (attention === "any") {
		return undefined;
	}
	return attention;
}

class SignalsListViewController {
	filters = new ListFilters(signalFilterSchema, { debounce: ["search"] });

	paginatedAlertsQuery = createPaginatedQuery({
		queryOptions: (pagination) =>
			listAlertsOptions({
				query: {
					search: this.filters.committed.search.trim() || undefined,
					attention: attentionQuery(this.filters.committed.attention),
					...pagination,
				},
			}),
	});

	query = $derived(this.paginatedAlertsQuery.query);
}

const ctx = new Context<SignalsListViewController>("SignalsListViewController");
export const initSignalsListViewController = () => ctx.set(new SignalsListViewController());
