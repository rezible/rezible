import { z } from "zod";
import type { KnowledgeGraphEntitySummary } from "$lib/api";

export type EntityCategory = KnowledgeGraphEntitySummary["category"];

// A record, so the compiler reports a category the API adds or removes.
const entityCategories: Record<EntityCategory, true> = {
	system_function: true,
	system: true,
	container: true,
	component: true,
	infrastructure: true,
	code: true,
	actor: true,
	process: true,
	concern: true,
	decision: true,
	signal: true,
};

export const entityCategorySchema = z.enum(
	Object.keys(entityCategories) as [EntityCategory, ...EntityCategory[]]
);

/** The categories among `categories` that the API accepts as an entity category. */
export function entityCategoriesOf(categories: readonly string[]): EntityCategory[] {
	const valid: EntityCategory[] = [];
	for (const category of categories) {
		const parsed = entityCategorySchema.safeParse(category);
		if (parsed.success) {
			valid.push(parsed.data);
		}
	}
	return valid;
}

/** The map's entity filters. No categories loads the categories the map draws. */
export type GraphQuery = {
	readonly categories: readonly EntityCategory[];
	readonly kinds: readonly string[];
};

/** Deduplicated and sorted, so equal filters have equal keys. */
export function normalizeGraphQuery(query: GraphQuery): GraphQuery {
	return Object.freeze({
		categories: Object.freeze([...new Set(query.categories)].sort()),
		kinds: Object.freeze([...new Set(query.kinds)].sort()),
	});
}

export function graphQueryKey(query: GraphQuery): string {
	return JSON.stringify([query.categories, query.kinds]);
}
