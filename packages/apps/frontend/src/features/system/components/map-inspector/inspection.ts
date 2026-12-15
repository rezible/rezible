import type { GraphEntity, GraphRelationship, GraphSubset } from "$features/system/lib/system-map/graph";
import type { MapSelection } from "$features/system/lib/system-map/presentation";
import {
	entityKindLabel,
	entityLabel,
	relationshipPredicateLabel,
} from "$features/system/lib/system-map/labels";
import { predicateFamily } from "$features/system/lib/system-map/model";
import { breadcrumb, isPlacementUnknown, placementTargets } from "$features/system/lib/system-map/placement";
import { drawableRelationships } from "$features/system/lib/system-map/rollup";
import { selectionIsAvailable } from "$features/system/lib/system-map/selection";
import {
	buildStructureTree,
	type StructureNode,
	type StructureTree,
} from "$features/system/lib/system-map/structure";

export type InspectedRelationship = {
	relationship: GraphRelationship;
	source?: GraphEntity;
	target?: GraphEntity;
};

/** A most specific placement target, with its infrastructure ancestry. */
export type InspectedPlacement = { entity: GraphEntity; breadcrumb: string };

/** What the structure tree says about a map entity. */
export type InspectedStructure =
	| { level: "landscape"; systemCount: number; runtimeCount: number }
	| { level: "system"; runtimeCount: number }
	| {
			level: "runtime";
			implementationCount: number;
			runsOn: readonly InspectedPlacement[];
			/** A container with no loaded placement. */
			placementUnknown: boolean;
	  };

export type MapInspection = {
	selection?: MapSelection;
	available: boolean;
	entity?: GraphEntity;
	/** Present when the entity is drawn on the map. */
	structure?: InspectedStructure;
	relationship?: InspectedRelationship;
	summary?: {
		relationships: readonly InspectedRelationship[];
		missingRelationshipIds: readonly string[];
		distinctContributorCount: number;
	};
	/** Relationships incident to the selected entity that the structure view draws as connections. */
	incidentRelationships: readonly InspectedRelationship[];
	/** The rest of its supplied relationships, including unresolved records and the tree's contains. */
	undrawnRelationships: readonly InspectedRelationship[];
	/** Sources of the entity's other contains claims; the entity is unloaded when outside the subset. */
	alsoClaimedBy: readonly { id: string; entity?: GraphEntity }[];
	/** Targets of its implementation relationships, such as repositories; unloaded ones by id. */
	builtFrom: readonly { id: string; entity?: GraphEntity }[];
};

export type MapInspectorItem = {
	id: string;
	label: string;
	detail: string;
	target: MapSelection;
};

const allRelationships = (graph: GraphSubset): readonly GraphRelationship[] => [
	...graph.relationships,
	...graph.unresolvedRelationships,
];

const inspectedRelationship = (
	relationship: GraphRelationship,
	entitiesById: ReadonlyMap<string, GraphEntity>
): InspectedRelationship => ({
	relationship,
	source: entitiesById.get(relationship.source),
	target: entitiesById.get(relationship.target),
});

const endpointInventoryLabel = (entity?: GraphEntity): string =>
	entity ? entityLabel(entity) : "Unavailable in this subset";

const countRuntimes = (node: StructureNode): number => {
	if (node.type === "card") {
		return 1;
	}
	return node.children.reduce((total, child) => total + countRuntimes(child), 0);
};

function inspectStructure(
	graph: GraphSubset,
	tree: StructureTree,
	entitiesById: ReadonlyMap<string, GraphEntity>,
	entityId: string
): InspectedStructure | undefined {
	const node = tree.nodes.get(entityId);
	if (!node) {
		return undefined;
	}

	if (node.type === "card") {
		const targets = placementTargets(graph).get(node.id) ?? [];
		return {
			level: "runtime",
			implementationCount: node.implementationCount,
			runsOn: targets.map((entity) => ({ entity, breadcrumb: breadcrumb(entitiesById, entity.id) })),
			placementUnknown: isPlacementUnknown(graph, node.entity, targets),
		};
	}

	const runtimeCount = countRuntimes(node);
	if (node.level === "system") {
		return { level: "system", runtimeCount };
	}
	const systemCount = node.children.filter((child) => child.type === "region").length;
	return { level: "landscape", systemCount, runtimeCount };
}

/** Resolves canonical supplied records only. Missing summary contributors remain explicit. */
export const resolveInspection = (graph: GraphSubset, selection: MapSelection | undefined): MapInspection => {
	const entitiesById = new Map(graph.entities.map((entity) => [entity.id, entity]));
	const relationshipsById = new Map(
		allRelationships(graph).map((relationship) => [relationship.id, relationship])
	);
	const available = selectionIsAvailable(graph, selection);

	const empty = { incidentRelationships: [], undrawnRelationships: [], alsoClaimedBy: [], builtFrom: [] };
	if (!selection) return { available, ...empty };

	switch (selection.kind) {
		case "entity": {
			const entity = entitiesById.get(selection.entityId);
			if (!entity) return { selection, available, ...empty };

			const tree = buildStructureTree(graph);
			const drawn = new Set(drawableRelationships(graph, tree).map((relationship) => relationship.id));
			const incident = allRelationships(graph).filter(
				(relationship) => relationship.source === entity.id || relationship.target === entity.id
			);
			const inspect = (relationship: GraphRelationship) =>
				inspectedRelationship(relationship, entitiesById);
			const builtFrom = incident
				.filter(
					(relationship) =>
						relationship.source === entity.id &&
						predicateFamily(graph.model, relationship.predicate) === "implementation"
				)
				.map(({ target }) => ({ id: target, entity: entitiesById.get(target) }));
			return {
				selection,
				available,
				entity,
				structure: inspectStructure(graph, tree, entitiesById, entity.id),
				incidentRelationships: incident.filter(({ id }) => drawn.has(id)).map(inspect),
				undrawnRelationships: incident.filter(({ id }) => !drawn.has(id)).map(inspect),
				alsoClaimedBy: (entity.otherParentIds ?? []).map((id) => ({
					id,
					entity: entitiesById.get(id),
				})),
				builtFrom,
			};
		}
		case "relationship": {
			const relationship = relationshipsById.get(selection.relationshipId);
			return {
				selection,
				available,
				relationship: relationship ? inspectedRelationship(relationship, entitiesById) : undefined,
				...empty,
			};
		}
		case "summary": {
			const relationshipIds = [...new Set(selection.relationshipIds)];
			const relationships: InspectedRelationship[] = [];
			const missingRelationshipIds: string[] = [];

			for (const relationshipId of relationshipIds) {
				const relationship = relationshipsById.get(relationshipId);
				if (relationship) {
					relationships.push(inspectedRelationship(relationship, entitiesById));
				} else {
					missingRelationshipIds.push(relationshipId);
				}
			}

			return {
				selection,
				available,
				summary: {
					relationships,
					missingRelationshipIds,
					distinctContributorCount: relationshipIds.length,
				},
				...empty,
			};
		}
	}
};

const compareItemNames = (a: MapInspectorItem, b: MapInspectorItem): number =>
	a.label.localeCompare(b.label) || a.id.localeCompare(b.id);

/**
 * Lists every supplied canonical record without consulting map projection or layout: entities, then
 * relationships, each sorted by name.
 */
export const buildInspectionItems = (graph: GraphSubset): MapInspectorItem[] => {
	const entitiesById = new Map(graph.entities.map((entity) => [entity.id, entity]));
	const entityItems = graph.entities.map<MapInspectorItem>((entity) => ({
		id: `entity:${entity.id}`,
		label: entityLabel(entity),
		detail: entityKindLabel(entity.kind),
		target: { kind: "entity", entityId: entity.id },
	}));

	const relationshipItems = allRelationships(graph).map<MapInspectorItem>((relationship) => ({
		id: `relationship:${relationship.id}`,
		label: relationshipPredicateLabel(relationship.predicate),
		detail: `${endpointInventoryLabel(entitiesById.get(relationship.source))} → ${endpointInventoryLabel(entitiesById.get(relationship.target))}`,
		target: { kind: "relationship", relationshipId: relationship.id },
	}));

	return [...entityItems.toSorted(compareItemNames), ...relationshipItems.toSorted(compareItemNames)];
};
