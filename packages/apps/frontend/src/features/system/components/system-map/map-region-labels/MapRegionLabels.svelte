<script lang="ts">
	import { ViewportPortal } from "@xyflow/svelte";
	import { fitLabel } from "$features/system/lib/system-map/label-measure";
	import {
		REGION_LABEL_HEIGHT,
		REGION_NAME_PADDING_X,
		REGION_PADDING,
		regionLabelFont,
	} from "$features/system/lib/system-map/layout";
	import { cn } from "$lib/utils";
	import { REGION_LABEL_Z, type FlowNode, type RegionFlowNode } from "../projection";

	type Props = { nodes: FlowNode[]; zoom: number };
	const { nodes, zoom }: Props = $props();

	/**
	 * Landscape names, and the names of systems holding subsystems, sit top-left inside the outline, on the
	 * bottom of the label band so a name taller than the band grows into the margin above it rather than over
	 * the first child region. Other system names are centred.
	 */
	const labels = $derived(
		nodes
			.filter((node): node is RegionFlowNode => node.type === "system-map-region")
			.map((region) => {
				const box = { ...region.position, width: region.width ?? 0, height: region.height ?? 0 };
				const level = region.data.region.level;
				const top =
					level === "landscape" ||
					region.data.region.children.some((child) => child.type === "region");
				let area = box;
				if (top) {
					area = { ...box, height: REGION_PADDING + REGION_LABEL_HEIGHT };
				}
				const font = regionLabelFont(level);
				const maxWidth = area.width - (2 * REGION_NAME_PADDING_X) / zoom;
				// Constant on screen, unless the region is too narrow on screen for the name to fit.
				const fitted = fitLabel(region.data.label, { ...font, size: font.size / zoom }, maxWidth);
				return { id: region.id, lines: fitted.lines, size: fitted.size, level, top, area };
			})
	);
</script>

<!-- Drawn over the regions at the landscape band, where a label band is too small to read on screen. -->
<ViewportPortal target="front" class="pointer-events-none absolute inset-0" style="z-index: {REGION_LABEL_Z}">
	{#each labels as { id, lines, size, level, top, area } (id)}
		<div
			class={cn(
				"region-labels absolute flex",
				top ? "items-end justify-start" : "items-center justify-center"
			)}
			style:left="{area.x}px"
			style:top="{area.y}px"
			style:width="{area.width}px"
			style:height="{area.height}px"
		>
			<span
				class="name text-foreground flex max-w-full min-w-0 flex-col font-semibold uppercase"
				class:landscape={level === "landscape"}
				class:text-center={!top}
				style:font-size="{size}px"
			>
				{#each lines as line, index (index)}
					<span class="truncate">{line}</span>
				{/each}
			</span>
		</div>
	{/each}
</ViewportPortal>

<style>
	.region-labels {
		/* The padding matches REGION_NAME_PADDING_X and REGION_NAME_PADDING_Y. */
		padding: calc(4px / var(--map-zoom, 1)) calc(12px / var(--map-zoom, 1));
	}

	/* The line height matches REGION_NAME_LINE_HEIGHT; the size is set inline. */
	.name {
		line-height: 1.3;
		letter-spacing: 0.06em;
	}

	.name.landscape {
		letter-spacing: 0.14em;
	}
</style>
