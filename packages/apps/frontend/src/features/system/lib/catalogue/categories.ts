import type { ListKnowledgeGraphEntitiesData } from "$lib/api";
import { getMapCategoryDisplay } from "$features/system/lib/system-map/category";

export type EntityCategory = NonNullable<
	NonNullable<ListKnowledgeGraphEntitiesData["query"]>["category"]
>[number];

// From the broadest grouping to the most specific, then the context categories.
const entityCategories: readonly EntityCategory[] = [
	"system_function",
	"system",
	"container",
	"component",
	"infrastructure",
	"code",
	"actor",
	"process",
	"concern",
	"decision",
	"signal",
];

/** The catalogue's Category filter choices, labelled as the system map labels them. */
export const entityCategoryOptions = entityCategories.map((value) => ({
	value,
	label: getMapCategoryDisplay(value).categoryLabel,
}));
