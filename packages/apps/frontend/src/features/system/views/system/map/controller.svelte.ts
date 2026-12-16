import { Context, watch } from "runed";
import { useSearchParams } from "runed/kit";
import { onDestroy } from "svelte";
import { MediaQuery } from "svelte/reactivity";
import { createQuery, keepPreviousData, useQueryClient } from "@tanstack/svelte-query";
import { z } from "zod";

import type { DeploymentViewHandle } from "$features/system/components/deployment-view";
import type { SystemMapHandle } from "$features/system/components/system-map";
import { knowledgeModelOptions } from "$features/system/lib/knowledge-model";
import { getMapCategoryDisplay } from "$features/system/lib/system-map/category";
import type { DetailMode } from "$features/system/lib/system-map/detail";
import type { GraphSubset } from "$features/system/lib/system-map/graph";
import { emptyMapModel, mapCategories, mapModel } from "$features/system/lib/system-map/model";
import type { MapSelection } from "$features/system/lib/system-map/presentation";
import type { RelationshipMode } from "$features/system/lib/system-map/rollup";
import { reconcileSelection } from "$features/system/lib/system-map/selection";
import {
	entityCategoriesOf,
	entityCategorySchema,
	graphQueryKey,
	normalizeGraphQuery,
	type GraphQuery,
} from "$features/system/lib/system-map/query";
import { loadGraph, type PublishedGraph } from "./loader";

/** Wide enough for the map and the inspector side by side. */
const INSPECTOR_OPEN_QUERY = "(min-width: 1280px)";

const filterSchema = z.object({
	categories: z.array(entityCategorySchema).default([]).catch([]),
	kinds: z.array(z.string()).default([]).catch([]),
	/** Structure is the default and leaves the URL; the back button returns to it from deployment. */
	view: z.enum(["structure", "deployment"]).default("structure").catch("structure"),
});

export type MapViewKind = z.infer<typeof filterSchema>["view"];

const emptyGraph: GraphSubset = {
	model: emptyMapModel,
	entities: [],
	relationships: [],
	unresolvedRelationships: [],
	enumeration: { scope: "query", stopReason: "exhausted" },
};

const queryDescription = (query: GraphQuery): string => {
	const categories = query.categories.length
		? query.categories.map((category) => getMapCategoryDisplay(category).categoryLabel).join(", ")
		: "structure and deployment categories";
	const kinds = query.kinds.length ? query.kinds.join(", ") : "all kinds";
	return `${categories}; ${kinds}`;
};

export class SystemMapViewController {
	private queryClient = useQueryClient();
	private modelQuery = createQuery(() => knowledgeModelOptions());
	private params = useSearchParams(filterSchema, { noScroll: true });

	filters = $derived(filterSchema.parse(this.params));
	requestedQuery = $derived.by(() =>
		normalizeGraphQuery({ categories: this.filters.categories, kinds: this.filters.kinds })
	);
	private requestedQueryKey = $derived(graphQueryKey(this.requestedQuery));

	/**
	 * Loads the requested filters' graph on entry, on filter changes and on refresh. A load replaced by a
	 * newer one is cancelled and neither publishes nor reports an error.
	 */
	graphQuery = createQuery(() => {
		const query = this.requestedQuery;
		return {
			queryKey: ["system-map-graph", query.categories, query.kinds],
			queryFn: async ({ signal }: { signal: AbortSignal }) => ({
				data: await loadGraph(this.queryClient, query, signal),
			}),
			// Every entry and filter change loads afresh: no cached graph for a key outlives its observer.
			staleTime: 0,
			gcTime: 0,
			// Keeps the previous filters' graph as the result while the requested one loads.
			placeholderData: keepPreviousData,
			retry: false,
			refetchInterval: false as const,
			refetchOnWindowFocus: false,
			refetchOnReconnect: false,
		};
	});
	loading = $derived(this.graphQuery.isFetching);
	/** The requested filters' load failure. A failure of a superseded load is never reported. */
	loadError = $derived(this.graphQuery.isError ? this.graphQuery.error : undefined);

	/**
	 * The requested filters' graph once a load of it has completed. Placeholder data from other filters and
	 * data shown while a load is running never publish.
	 */
	private completedResult = $derived.by(() => {
		const query = this.graphQuery;
		if (!query.isSuccess || query.isPlaceholderData || query.isFetching) {
			return undefined;
		}
		return query.data.data;
	});

	/** The last graph loaded, kept through later loads and failures, including those for other filters. */
	published = $state.raw<PublishedGraph>();
	graph = $derived(this.published?.graph ?? emptyGraph);
	loaded = $derived(this.published !== undefined);
	entityCount = $derived(this.graph.entities.length);
	hasArchitecturalEntities = $derived.by(() => {
		const categories = new Set(mapCategories(this.graph.model));
		return this.graph.entities.some((entity) => categories.has(entity.category));
	});
	/** Every category the model knows, for the filter. */
	categoryOptions = $derived(
		this.modelQuery.data ? [...mapModel(this.modelQuery.data.data).categories.keys()] : []
	);
	selection = $state<MapSelection>();
	// The inspector starts closed where it would leave the map too narrow to read.
	inspectorOpen = $state(new MediaQuery(INSPECTOR_OPEN_QUERY).current);
	mapView = $derived(this.filters.view);
	mapHandle = $state<SystemMapHandle>();
	deploymentHandle = $state<DeploymentViewHandle>();
	/** The placement target Explore deployment asked the deployment view to open at, until it is shown. */
	private pendingDeploymentFocus = $state<string>();
	detailMode = $state<DetailMode>("auto");
	relationshipMode = $state<RelationshipMode>("focused");

	availableKinds = $derived.by(() => {
		const kinds = new Set(this.filters.kinds);
		for (const entity of this.published?.graph.entities ?? []) kinds.add(entity.kind);
		return [...kinds].sort();
	});

	hasFilters = $derived(this.filters.categories.length > 0 || this.filters.kinds.length > 0);
	showingPriorQuery = $derived(
		this.published !== undefined && graphQueryKey(this.published.query) !== this.requestedQueryKey
	);
	priorQueryLabel = $derived(this.published ? queryDescription(this.published.query) : "previous filters");
	requestedQueryLabel = $derived(queryDescription(this.requestedQuery));

	constructor() {
		watch(
			() => this.completedResult,
			(result) => this.acceptPublication(result)
		);
		watch(
			() => this.mapView,
			(view) => this.discardCommandsForOtherViews(view),
			{ lazy: true }
		);
		watch(
			() => [this.deploymentHandle, this.pendingDeploymentFocus] as const,
			([handle, targetId]) => {
				if (handle && targetId && this.mapView === "deployment") {
					this.pendingDeploymentFocus = undefined;
					handle.focus(targetId);
				}
			}
		);

		onDestroy(() => this.dispose());
	}

	isCategorySelected(category: string): boolean {
		return this.filters.categories.some((selected) => selected === category);
	}

	categoryChanged = (category: string, checked: boolean) => {
		const [entityCategory] = entityCategoriesOf([category]);
		if (!entityCategory) {
			return;
		}
		const categories = new Set(this.filters.categories);
		if (checked) categories.add(entityCategory);
		else categories.delete(entityCategory);
		this.params.update({ categories: [...categories].sort() });
	};

	isKindSelected(kind: string): boolean {
		return this.filters.kinds.includes(kind);
	}

	kindChanged = (kind: string, checked: boolean) => {
		const kinds = new Set(this.filters.kinds);
		if (checked) kinds.add(kind);
		else kinds.delete(kind);
		this.params.update({ kinds: [...kinds].sort() });
	};

	clearFilters = () => this.params.update({ categories: [], kinds: [] });
	refresh = () => void this.graphQuery.refetch();
	toggleInspector = () => (this.inspectorOpen = !this.inspectorOpen);

	setSelection = (selection: MapSelection | undefined) => {
		this.selection = selection;
		if (selection) {
			this.inspectorOpen = true;
		}
	};

	setMapView = (view: MapViewKind) => {
		this.discardCommandsForOtherViews(view);
		this.params.update({ view });
	};

	/** Opens the deployment view, which scrolls to the target once it is shown. */
	exploreDeployment = (targetId: string) => {
		this.mapHandle?.cancelReveal();
		this.pendingDeploymentFocus = targetId;
		this.params.update({ view: "deployment" });
	};

	/** Shows the structure map, whose viewport moves to the entity once the map is visible and measured. */
	showInStructure = (entityId: string) => {
		this.pendingDeploymentFocus = undefined;
		this.params.update({ view: "structure" });
		this.mapHandle?.reveal({ kind: "entity", entityId });
	};

	/** A command is for one view; leaving that view, or switching to the other, drops it. */
	private discardCommandsForOtherViews(view: MapViewKind) {
		if (view !== "deployment") {
			this.pendingDeploymentFocus = undefined;
		}
		if (view !== "structure") {
			this.mapHandle?.cancelReveal();
		}
	}

	/** Publishes a newly loaded graph and reconciles the selection against it. */
	private acceptPublication(result: PublishedGraph | undefined): void {
		if (!result || result === this.published) {
			return;
		}

		this.published = result;
		this.selection = reconcileSelection(result.graph, this.selection);
	}

	dispose(): void {
		this.params.cleanup();
	}
}

const ctx = new Context<SystemMapViewController>("SystemMapViewController");
export const initSystemMapViewController = () => ctx.set(new SystemMapViewController());
export const useSystemMapViewController = () => ctx.get();
