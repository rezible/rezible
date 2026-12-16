import { createQuery } from "@tanstack/svelte-query";
import { Context } from "runed";
import { z } from "zod";
import { listKnowledgeGraphEntitiesOptions, listKnowledgeProposalsOptions } from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { ListFilters } from "$lib/list-filters.svelte";
import { entityRowView, possibleMatchesByEntity } from "$features/system/lib/catalogue/proposals";
import { entityCategoryOptions, type EntityCategory } from "$features/system/lib/catalogue/categories";

export const entityStatusOptions = [
	{ value: "active", label: "Active" },
	{ value: "withdrawn", label: "Withdrawn" },
] as const;

const catalogueParamsSchema = z.object({
	search: z.string().default("").catch(""),
	/** Selected categories, comma-separated; empty lists every category. */
	category: z.string().default("").catch(""),
	status: z
		.enum(entityStatusOptions.map((option) => option.value))
		.default("active")
		.catch("active"),
});

/** One request covers the proposals naming a page of entities. */
const POSSIBLE_MATCHES_PAGE_SIZE = 50;

const knownCategories = new Set<string>(entityCategoryOptions.map((option) => option.value));

export class CatalogueController {
	filters = new ListFilters(catalogueParamsSchema, { debounce: ["search"] });

	selectedCategories = $derived(
		this.filters.values.category.split(",").filter((category) => knownCategories.has(category))
	);

	setCategories = (categories: string[]) => {
		this.filters.update({ category: categories.join(",") });
	};

	private committedCategories = $derived.by((): EntityCategory[] | undefined => {
		const categories = this.filters.committed.category
			.split(",")
			.filter((category): category is EntityCategory => knownCategories.has(category));
		if (categories.length === 0) {
			return undefined;
		}
		return categories;
	});

	entities = createPaginatedQuery({
		queryOptions: (pagination) =>
			listKnowledgeGraphEntitiesOptions({
				query: {
					category: this.committedCategories,
					withdrawn: this.filters.committed.status === "withdrawn" || undefined,
					search: this.filters.committed.search.trim() || undefined,
					...pagination,
				},
			}),
	});

	entitiesQuery = $derived(this.entities.query);

	private pageEntityIds = $derived((this.entitiesQuery.data?.data ?? []).map((entity) => entity.id));

	// One request finds the pending proposals naming any entity on the page.
	private possibleMatchesQuery = createQuery(() => ({
		...listKnowledgeProposalsOptions({
			query: {
				status: ["pending"],
				entityId: this.pageEntityIds,
				page: 1,
				pageSize: POSSIBLE_MATCHES_PAGE_SIZE,
			},
		}),
		enabled: this.pageEntityIds.length > 0,
	}));

	private possibleMatches = $derived(possibleMatchesByEntity(this.possibleMatchesQuery.data?.data ?? []));

	entityRows = $derived(
		(this.entitiesQuery.data?.data ?? []).map((entity) => entityRowView(entity, this.possibleMatches))
	);
}

const ctx = new Context<CatalogueController>("CatalogueController");
export const initCatalogueController = () => ctx.set(new CatalogueController());
export const useCatalogueController = () => ctx.get();
