import type { GraphSubset } from "$features/system/lib/system-map/graph";
import type { MapSelection } from "$features/system/lib/system-map/presentation";

export type DeploymentViewProps = {
	graph: GraphSubset;
	selection?: MapSelection;
	onSelectionChange: (selection: MapSelection | undefined, trigger?: HTMLElement) => void;
	onShowInStructure: (entityId: string) => void;
};

export type DeploymentViewHandle = {
	/** Scrolls to a placement target's section and highlights it briefly. */
	focus(targetId: string): void;
};
