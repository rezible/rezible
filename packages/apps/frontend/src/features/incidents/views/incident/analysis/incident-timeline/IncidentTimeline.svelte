<script lang="ts">
	import "vis-timeline/styles/vis-timeline-graph2d.css";
	import "./timeline-styles.css";

	import { watch } from "runed";
	import { initIncidentTimeline } from "./controller.svelte";

	import { fromAbsolute } from "@internationalized/date";

	import IncidentTimelineMinimap from "./IncidentTimelineMinimap.svelte";
	import IncidentTimelineContextMenu from "./IncidentTimelineContextMenu.svelte";
	import { useIncidentAnalysis } from "../controller.svelte";

	const analysis = useIncidentAnalysis();

	const controller = initIncidentTimeline();

	let containerRef = $state<HTMLElement>(null!);
	watch(
		() => containerRef,
		(ref) => {
			controller.mountTimeline(ref);
		}
	);

	const onContextMenu = (e: MouseEvent & { currentTarget: HTMLElement }) => {
		e.preventDefault();

		const clickPos = { x: e.x, y: e.y };
		const containerRect = e.currentTarget.getBoundingClientRect();
		const { item, timestampMs } = controller.contextMenuTarget(e, e.currentTarget);
		const timestamp = fromAbsolute(timestampMs, controller.view.timezone);

		analysis.setContextMenu({
			timeline: {
				clickPos,
				timestamp,
				item,
				containerRect,
				close: closeContextMenu,
			},
		});
	};

	const closeContextMenu = () => {
		analysis.clearContextMenu();
	};
</script>

<div class="flex h-full w-full flex-col">
	<p class="shrink-0 px-2 py-1 text-right text-xs text-muted-foreground">
		Times in {controller.view.timezone}
	</p>
	<div
		id="timeline-minimap-container"
		class="relative min-h-0 w-full flex-1 overflow-hidden border"
		role="presentation"
		oncontextmenu={onContextMenu}
		onclickcapture={closeContextMenu}
	>
		<div class="w-full" style="height: 95%" bind:this={containerRef}></div>
		<div class="w-full border-t" style="height: 5%">
			<IncidentTimelineMinimap />
		</div>
	</div>
</div>

{#if !!analysis.contextMenu.timeline}
	<IncidentTimelineContextMenu {...analysis.contextMenu.timeline} />
{/if}
