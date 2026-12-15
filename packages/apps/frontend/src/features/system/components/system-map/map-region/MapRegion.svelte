<script lang="ts">
	import { Handle, Position } from "@xyflow/svelte";
	import { fitLabel } from "$features/system/lib/system-map/label-measure";
	import {
		REGION_LABEL_HEIGHT,
		REGION_PADDING,
		regionLabelFont,
	} from "$features/system/lib/system-map/layout";
	import { useSystemMapController } from "../controller.svelte";
	import type { RegionNodeProps } from "../projection";

	type Props = RegionNodeProps;
	const { data, selected, width = 0, height = 0 }: Props = $props();

	/** The name's size in map units: constant on screen, capped so two lines fit the label band. */
	const MAX_LABEL_SIZE = 26;

	const controller = useSystemMapController();
	const level = $derived(data.region.level);
	const labelWidth = $derived(width - 2 * REGION_PADDING);
	// Shrinks below the on-screen size only where the region is too narrow on screen for its name.
	const fittedLabel = $derived.by(() => {
		const font = regionLabelFont(level);
		const size = Math.min(font.size / controller.zoom, MAX_LABEL_SIZE);
		return fitLabel(data.label, { ...font, size }, labelWidth);
	});
</script>

<!-- Svelte Flow draws an edge only between handles; the edge component ignores their position. -->
<Handle type="target" position={Position.Top} class="pointer-events-none opacity-0" aria-hidden="true" />
<div class="map-region h-full w-full" title={data.label}>
	<svg class="shape-svg" {width} {height} viewBox="0 0 {width} {height}" aria-hidden="true">
		<path
			d={data.path}
			class="shape"
			class:landscape={level === "landscape"}
			class:system={level === "system"}
			class:highlighted={data.highlighted}
			class:footprint={data.footprint}
			class:selected
		/>
	</svg>
	<!-- The landscape band draws its labels over the region contents instead; see MapRegionLabels. -->
	{#if data.band !== "landscape"}
		<div
			class="label-band absolute flex min-w-0 items-end"
			style:left="{REGION_PADDING}px"
			style:top="0px"
			style:width="{labelWidth}px"
			style:height="{REGION_PADDING + REGION_LABEL_HEIGHT}px"
		>
			<span
				class="name text-foreground flex min-w-0 flex-col font-semibold uppercase"
				class:landscape={level === "landscape"}
				style:font-size="{fittedLabel.size}px"
			>
				{#each fittedLabel.lines as line, index (index)}
					<span class="truncate">{line}</span>
				{/each}
			</span>
		</div>
	{/if}
</div>
<Handle type="source" position={Position.Top} class="pointer-events-none opacity-0" aria-hidden="true" />

<style>
	/* Only the outline takes the pointer, so the corners outside it fall through to the region behind. */
	:global(.svelte-flow__node-system-map-region) {
		pointer-events: none !important;
	}

	:global(.svelte-flow__node:focus-visible) > .map-region .shape {
		stroke: var(--ring);
		stroke-width: calc(2px / var(--map-zoom, 1));
	}

	.shape-svg {
		position: absolute;
		inset: 0;
		overflow: visible;
	}

	/* Systems sit on the raised card surface with a solid stroke; landscapes on the canvas with a dashed one. */
	.shape {
		pointer-events: visiblePainted;
		cursor: pointer;
		fill: var(--card);
		stroke: var(--border);
		stroke-width: calc(1px / var(--map-zoom, 1));
	}

	.shape.landscape {
		fill: var(--background);
		stroke-dasharray: calc(6px / var(--map-zoom, 1)) calc(4px / var(--map-zoom, 1));
	}

	.shape:hover {
		stroke: var(--muted-foreground);
	}

	.shape.highlighted {
		stroke: var(--primary);
	}

	.shape.footprint {
		stroke: var(--primary);
		stroke-dasharray: calc(6px / var(--map-zoom, 1)) calc(4px / var(--map-zoom, 1));
	}

	.shape.selected {
		fill: var(--selection);
		stroke: var(--primary);
		stroke-width: calc(2px / var(--map-zoom, 1));
		stroke-dasharray: none;
	}

	.label-band {
		padding-bottom: 8px;
	}

	/* The size is set inline: constant on screen, capped by MAX_LABEL_SIZE and fitted to the region. */
	.name {
		line-height: 1.2;
		letter-spacing: 0.06em;
	}

	.name.landscape {
		letter-spacing: 0.14em;
	}
</style>
