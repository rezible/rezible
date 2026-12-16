import {
	expandKnowledgeGraphRelationships,
	selectKnowledgeGraphEntities,
	type KnowledgeGraphEntitySummary,
} from "$lib/api";
import type { QueryClient } from "@tanstack/svelte-query";
import {
	isStale,
	type GraphEntity,
	type GraphRelationship,
	type GraphSubset,
} from "$features/system/lib/system-map/graph";
import { mapCategories, mapModel, type MapModel } from "$features/system/lib/system-map/model";
import { knowledgeModelOptions } from "$features/system/lib/knowledge-model";
import {
	entityCategoriesOf,
	type EntityCategory,
	type GraphQuery,
} from "$features/system/lib/system-map/query";

const ENTITY_PAGE_LIMIT = 100;
const RELATIONSHIP_PAGE_LIMIT = 200;
const MAX_ENTITIES = 500;
const MAX_RELATIONSHIPS = 2_000;
const MAX_REQUESTS = 30;

/** A loaded graph and the filters it was loaded for, published together. */
export type PublishedGraph = {
	readonly query: GraphQuery;
	readonly graph: GraphSubset;
};

type LoadRun = {
	readonly signal: AbortSignal;
	requestCount: number;
};

function hasCursor(cursor: string | undefined): cursor is string {
	return cursor !== undefined && cursor.length > 0;
}

function compareIds(left: { id: string }, right: { id: string }): number {
	return left.id < right.id ? -1 : left.id > right.id ? 1 : 0;
}

function retainEntities(
	incoming: readonly KnowledgeGraphEntitySummary[],
	retained: Map<string, GraphEntity>
): boolean {
	let overflow = false;
	for (const entity of [...incoming].sort(compareIds)) {
		const record = Object.freeze({
			id: entity.id,
			category: entity.category,
			kind: entity.kind,
			name: entity.displayName,
			parentId: entity.parentId,
			otherParentIds: Object.freeze([...entity.otherParentIds]),
			stale: isStale(entity.expiresAt),
		});
		if (retained.has(record.id)) {
			retained.set(record.id, record);
		} else if (retained.size < MAX_ENTITIES) {
			retained.set(record.id, record);
		} else {
			overflow = true;
		}
	}
	return overflow;
}

function retainRelationships(
	incoming: readonly {
		id: string;
		sourceId: string;
		targetId: string;
		predicate: string;
		expiresAt?: string;
	}[],
	retained: Map<string, GraphRelationship>
): boolean {
	let overflow = false;
	for (const relationship of [...incoming].sort(compareIds)) {
		const record = Object.freeze({
			id: relationship.id,
			source: relationship.sourceId,
			target: relationship.targetId,
			predicate: relationship.predicate,
			stale: isStale(relationship.expiresAt),
		});
		if (retained.has(record.id)) {
			retained.set(record.id, record);
		} else if (retained.size < MAX_RELATIONSHIPS) {
			retained.set(record.id, record);
		} else {
			overflow = true;
		}
	}
	return overflow;
}

function makeGraph(
	model: MapModel,
	entitiesById: Map<string, GraphEntity>,
	relationshipsById: Map<string, GraphRelationship>,
	stopReason: GraphSubset["enumeration"]["stopReason"]
): GraphSubset {
	const entities = Object.freeze([...entitiesById.values()].sort(compareIds));
	const entityIds = new Set(entities.map((entity) => entity.id));
	const relationships: GraphRelationship[] = [];
	const unresolvedRelationships: GraphRelationship[] = [];
	for (const relationship of [...relationshipsById.values()].sort(compareIds)) {
		if (entityIds.has(relationship.source) && entityIds.has(relationship.target)) {
			relationships.push(relationship);
		} else {
			unresolvedRelationships.push(relationship);
		}
	}
	return Object.freeze({
		model,
		entities,
		relationships: Object.freeze(relationships),
		unresolvedRelationships: Object.freeze(unresolvedRelationships),
		enumeration: Object.freeze({ scope: "query" as const, stopReason }),
	});
}

/**
 * Loads the entities matching the query and the relationships among them, page by page, until the pages run
 * out or a cap is reached. Aborting the signal stops pagination. API failures reject with the client's ApiError.
 */
export async function loadGraph(
	queryClient: QueryClient,
	query: GraphQuery,
	signal: AbortSignal
): Promise<PublishedGraph> {
	const run: LoadRun = { signal, requestCount: 0 };

	const model = mapModel((await queryClient.fetchQuery(knowledgeModelOptions())).data);
	signal.throwIfAborted();
	const categories =
		query.categories.length > 0 ? query.categories : entityCategoriesOf(mapCategories(model));

	const entitiesById = new Map<string, GraphEntity>();
	const relationshipsById = new Map<string, GraphRelationship>();
	let entityCursor: string | undefined;
	let entityOverflow = false;
	let entityLimit = false;
	let relationshipLimit = false;
	let requestLimit = false;

	while (true) {
		if (run.requestCount >= MAX_REQUESTS) {
			requestLimit = true;
			break;
		}

		const entityPage = await fetchEntityPage(run, categories, query.kinds, entityCursor);
		entityOverflow ||= retainEntities(entityPage.entities, entitiesById);
		const nextEntityCursor = hasCursor(entityPage.nextCursor) ? entityPage.nextCursor : undefined;
		let relationshipCursor: string | undefined;

		while (true) {
			if (relationshipsById.size >= MAX_RELATIONSHIPS) {
				relationshipLimit = true;
				if (run.requestCount >= MAX_REQUESTS) requestLimit = true;
				break;
			}
			if (run.requestCount >= MAX_REQUESTS) {
				requestLimit = true;
				break;
			}

			const relationshipPage = await fetchRelationshipPage(
				run,
				entityPage.entitySelectionRef,
				relationshipCursor
			);
			if (retainRelationships(relationshipPage.relationships, relationshipsById)) {
				relationshipLimit = true;
				break;
			}

			if (!hasCursor(relationshipPage.nextCursor)) break;
			relationshipCursor = relationshipPage.nextCursor;
			if (relationshipsById.size >= MAX_RELATIONSHIPS) {
				relationshipLimit = true;
				if (run.requestCount >= MAX_REQUESTS) requestLimit = true;
				break;
			}
			if (run.requestCount >= MAX_REQUESTS) {
				requestLimit = true;
				break;
			}
		}

		if (relationshipLimit || requestLimit) break;
		if (entityOverflow) entityLimit = true;
		if (nextEntityCursor) {
			if (relationshipsById.size >= MAX_RELATIONSHIPS) relationshipLimit = true;
			if (run.requestCount >= MAX_REQUESTS) requestLimit = true;
			if (entityOverflow || entitiesById.size >= MAX_ENTITIES) entityLimit = true;
			if (relationshipLimit || requestLimit || entityLimit) break;
			entityCursor = nextEntityCursor;
			continue;
		}
		if (entityOverflow) entityLimit = true;
		break;
	}

	const graph = makeGraph(
		model,
		entitiesById,
		relationshipsById,
		stopReason(relationshipLimit, requestLimit, entityLimit)
	);
	return Object.freeze({ query, graph });
}

function stopReason(
	relationshipLimit: boolean,
	requestLimit: boolean,
	entityLimit: boolean
): GraphSubset["enumeration"]["stopReason"] {
	if (relationshipLimit) {
		return "relationship-limit";
	}
	if (requestLimit) {
		return "request-limit";
	}
	if (entityLimit) {
		return "entity-limit";
	}
	return "exhausted";
}

async function fetchEntityPage(
	run: LoadRun,
	categories: readonly EntityCategory[],
	kinds: readonly string[],
	cursor: string | undefined
) {
	run.requestCount += 1;
	const { data } = await selectKnowledgeGraphEntities({
		query: {
			category: [...categories],
			kind: kinds.length > 0 ? [...kinds] : undefined,
			cursor: hasCursor(cursor) ? cursor : undefined,
			limit: ENTITY_PAGE_LIMIT,
		},
		signal: run.signal,
		throwOnError: true,
	});
	run.signal.throwIfAborted();
	return data.data;
}

async function fetchRelationshipPage(run: LoadRun, entitySelectionRef: string, cursor: string | undefined) {
	run.requestCount += 1;
	const { data } = await expandKnowledgeGraphRelationships({
		query: {
			entitySelectionRef,
			cursor: hasCursor(cursor) ? cursor : undefined,
			limit: RELATIONSHIP_PAGE_LIMIT,
		},
		signal: run.signal,
		throwOnError: true,
	});
	run.signal.throwIfAborted();
	return data.data;
}
