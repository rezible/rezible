<script lang="ts">
	import {
		Controls,
		Panel,
		SvelteFlow,
		SvelteFlowProvider,
		type NodeTypes,
		type EdgeTypes,
	} from "@xyflow/svelte";
	import "@xyflow/svelte/dist/style.css";

	import { mode } from "mode-watcher";
	import type { RelationshipMode } from "$features/system/lib/system-map/rollup";
	import type { DetailMode } from "$features/system/lib/system-map/detail";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";

	import type { MapHighlights, MapSelection } from "$features/system/lib/system-map/presentation";
	import type { GraphSubset } from "$features/system/lib/system-map/graph";

	import MapCard from "./map-card/MapCard.svelte";
	import MapConnection from "./map-connection/MapConnection.svelte";
	import MapRegion from "./map-region/MapRegion.svelte";
	import MapRegionLabels from "./map-region-labels/MapRegionLabels.svelte";
	import MapModeSelects from "./map-mode-selects/MapModeSelects.svelte";
	import SystemMapViewport from "./SystemMapViewport.svelte";
	import { setSystemMapController, SystemMapController } from "./controller.svelte";

	export type SystemMapProps = {
		graph: GraphSubset;
		selection?: MapSelection;
		highlights?: MapHighlights;
		/** Emits the user's selection intention without owning an independent selection. */
		onSelectionChange: (selection: MapSelection | undefined, trigger?: HTMLElement) => void;
		/** Opens the host's deployment view at a placement target; without it, cards do not offer to. */
		onExploreDeployment?: (targetId: string) => void;
		detailMode?: DetailMode;
		relationshipMode?: RelationshipMode;
		/** Draws the floating Detail and Relationships panel; a host rendering its own selects turns it off. */
		viewControls?: boolean;
	};

	let {
		graph,
		selection,
		highlights,
		onSelectionChange,
		onExploreDeployment,
		detailMode = $bindable("auto"),
		relationshipMode = $bindable("focused"),
		viewControls = true,
	}: SystemMapProps = $props();

	const controller = setSystemMapController(
		new SystemMapController({
			graph: () => graph,
			selection: () => selection,
			highlights: () => highlights,
			detailMode: () => detailMode,
			relationshipMode: () => relationshipMode,
			onSelectionChange: (next, trigger) => onSelectionChange(next, trigger),
			onExploreDeployment: () => onExploreDeployment,
		})
	);
	const nodeTypes: NodeTypes = { "system-map-region": MapRegion, "system-map-card": MapCard };
	const edgeTypes: EdgeTypes = { "system-map-connection": MapConnection };

	export function fit() {
		controller.fit();
	}

	export function recenter() {
		controller.recenter();
	}

	export function reveal(target: MapSelection) {
		controller.reveal(target);
	}

	export function cancelReveal() {
		controller.cancelReveal();
	}
</script>

<SvelteFlowProvider>
	<div
		class="system-map relative h-full min-h-0 w-full"
		style:--map-zoom={controller.zoom}
		onkeydowncapture={controller.keydown}
	>
		<!-- Manual z-index keeps the tiers fixed: regions, connections, cards, then landscape band labels. -->
		<SvelteFlow
			{nodeTypes}
			{edgeTypes}
			bind:nodes={controller.nodes}
			bind:edges={controller.edges}
			colorMode={mode.current === "dark" ? "dark" : "light"}
			proOptions={{ hideAttribution: true }}
			maxZoom={2}
			zIndexMode="manual"
			nodesDraggable={false}
			nodesConnectable={false}
			elementsSelectable={false}
			deleteKey={null}
			onnodeclick={({ node, event }) => controller.selectNode(node.id, event)}
			onedgeclick={({ edge, event }) => controller.selectEdge(edge.id, event)}
			onedgepointerenter={({ edge }) => controller.hoverEdge(edge.id)}
			onedgepointerleave={() => controller.hoverEdge(undefined)}
			onpaneclick={controller.clearSelection}
			onmove={(_, viewport) => controller.viewportZoom(viewport.zoom)}
		>
			{#if viewControls}
				<Panel position="top-left" class="bg-card border-border space-y-2 rounded-md border p-2">
					<MapModeSelects bind:detailMode bind:relationshipMode />
				</Panel>
			{/if}
			<Panel
				position="bottom-right"
				class="bg-card border-border text-muted-foreground flex max-w-[calc(100%-5rem)] flex-wrap items-center gap-x-4 gap-y-1 rounded-md border px-3 py-2 text-xs"
			>
				<span class="flex items-center gap-1.5">
					<span class="swatch landscape" aria-hidden="true"></span>
					Landscape
				</span>
				<span class="flex items-center gap-1.5">
					<span class="swatch system" aria-hidden="true"></span>
					Software system
				</span>
				<span class="flex items-center gap-1.5">
					<span class="swatch runtime" aria-hidden="true"></span>
					Runtime
				</span>
				<span>Implementation grouped</span>
			</Panel>
			<SystemMapViewport {controller} />
			{#if controller.band === "landscape"}
				<MapRegionLabels nodes={controller.nodes} zoom={controller.zoom} />
			{/if}
			<Controls showFitView={false} showLock={false} />
		</SvelteFlow>
		{#if !controller.nodes.length}
			<div class="pointer-events-none absolute inset-0 flex items-center justify-center p-4">
				<EmptyState
					variant="panel"
					message="No architectural entities"
					detail="Adjust the filters or supply graph data to view the map."
					class="max-w-md"
				/>
			</div>
		{/if}
	</div>
</SvelteFlowProvider>

<style>
	.system-map :global(.svelte-flow) {
		--xy-background-color: var(--background);
	}

	.system-map :global(.svelte-flow__node:focus-visible) {
		outline: none;
	}

	/* Each level's fill and stroke, as the regions and cards draw them. */
	.swatch {
		width: 12px;
		height: 10px;
		border-radius: 2px;
		border-width: 1px;
	}

	.swatch.landscape {
		background: var(--background);
		border-color: var(--border);
		border-style: dashed;
	}

	.swatch.system {
		background: var(--card);
		border-color: var(--border);
		border-style: solid;
	}

	.swatch.runtime {
		background: color-mix(in srgb, var(--chart-2) 7%, var(--card));
		border-color: color-mix(in srgb, var(--chart-2) 35%, transparent);
		border-style: dotted;
	}
</style>
