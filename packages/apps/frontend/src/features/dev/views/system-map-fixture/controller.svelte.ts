import { createQuery } from "@tanstack/svelte-query";
import { Context, watch } from "runed";

import type { DeploymentViewHandle } from "$features/system/components/deployment-view";
import type { SystemMapHandle } from "$features/system/components/system-map";
import { knowledgeModelOptions } from "$features/system/lib/knowledge-model";
import type { GraphSubset } from "$features/system/lib/system-map/graph";
import { emptyMapModel, mapModel } from "$features/system/lib/system-map/model";
import type { MapHighlights, MapSelection } from "$features/system/lib/system-map/presentation";
import { reconcileSelection } from "$features/system/lib/system-map/selection";
import { systemMapFixtureScenarios, type FixtureScenarioId } from "./fixtures";

export class SystemMapFixtureController {
	scenario = $state<FixtureScenarioId>("terrain");
	selection = $state.raw<MapSelection>();
	mapView = $state<"structure" | "deployment">("structure");
	mapHandle = $state<SystemMapHandle>();
	deploymentHandle = $state<DeploymentViewHandle>();
	private pendingDeploymentFocus = $state<string>();

	private modelQuery = createQuery(() => knowledgeModelOptions());
	/** The fixtures use the model the backend serves, so they follow the same rules as the real map. */
	private model = $derived(this.modelQuery.data ? mapModel(this.modelQuery.data.data) : emptyMapModel);
	graph = $derived<GraphSubset>({ ...systemMapFixtureScenarios[this.scenario].graph, model: this.model });
	highlights = $derived<MapHighlights>({
		entityIds: this.selection?.kind === "entity" ? [this.selection.entityId] : [],
		relationshipIds:
			this.selection?.kind === "relationship"
				? [this.selection.relationshipId]
				: this.selection?.kind === "summary"
					? this.selection.relationshipIds
					: [],
	});

	sourceEntityCount = $derived(this.graph.entities.length);
	sourceRelationshipCount = $derived(
		this.graph.relationships.length + this.graph.unresolvedRelationships.length
	);
	unresolvedRelationshipCount = $derived(this.graph.unresolvedRelationships.length);
	partial = $derived(
		this.graph.enumeration.stopReason !== "exhausted" || this.unresolvedRelationshipCount > 0
	);

	constructor() {
		watch(
			() => [this.deploymentHandle, this.pendingDeploymentFocus] as const,
			([handle, targetId]) => {
				if (handle && targetId && this.mapView === "deployment") {
					this.pendingDeploymentFocus = undefined;
					handle.focus(targetId);
				}
			}
		);
	}

	setScenario = (value?: string) => {
		if (!value || !(value in systemMapFixtureScenarios) || value === this.scenario) return;
		this.scenario = value as FixtureScenarioId;
		this.selection = reconcileSelection(this.graph, this.selection);
	};

	setSelection = (selection: MapSelection | undefined) => {
		this.selection = selection;
	};

	setMapView = (value?: string) => {
		if (value !== "structure" && value !== "deployment") return;
		this.pendingDeploymentFocus = undefined;
		if (value === "deployment") {
			this.mapHandle?.cancelReveal();
		}
		this.mapView = value;
	};

	exploreDeployment = (targetId: string) => {
		this.mapHandle?.cancelReveal();
		this.pendingDeploymentFocus = targetId;
		this.mapView = "deployment";
	};

	showInStructure = (entityId: string) => {
		this.setMapView("structure");
		this.mapHandle?.reveal({ kind: "entity", entityId });
	};
}

const ctx = new Context<SystemMapFixtureController>("SystemMapFixtureController");
export const initSystemMapFixtureController = () => ctx.set(new SystemMapFixtureController());
export const useSystemMapFixtureController = () => ctx.get();
