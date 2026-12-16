<script lang="ts">
	import ClosedReviewBanner from "../review/ClosedReviewBanner.svelte";
	import { Button } from "$components/ui/button";
	import * as Tooltip from "$components/ui/tooltip";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { initIncidentAnalysisController } from "./controller.svelte";
	import { SystemAnalysis } from "$features/system";
	import { MapModeSelects } from "$features/system/components/system-map";
	import { useIncidentView } from "$features/incidents/views/incident/controller.svelte";
	import IncidentTimeline from "./incident-timeline/IncidentTimeline.svelte";
	import EventDialog from "./incident-timeline/event-dialog/EventDialog.svelte";
	import AnalysisInspector from "./inspector/AnalysisInspector.svelte";

	const viewController = useIncidentView();
	const controller = initIncidentAnalysisController();
	const retroQuery = $derived(viewController.retrospectiveQuery);
</script>

<div class="flex h-full min-h-0 min-w-0 flex-col overflow-hidden">
	<ClosedReviewBanner content="analysis" />
	<div class="shrink-0 px-(--page-inset) text-sm has-[*]:py-3">
		<LoadingQueryWrapper query={retroQuery} feedback="quiet" feedbackOnly>
			{#snippet loading()}
				<p role="status" class="text-muted-foreground">Loading analysis...</p>
			{/snippet}
			{#snippet error()}
				<span>The analysis could not be loaded.</span>
			{/snippet}
		</LoadingQueryWrapper>
	</div>
	{#if viewController.retrospective}
		{@render analysis()}
	{/if}
</div>

{#snippet analysis()}
	{#if !controller.systemAnalysis.analysisId}
		<p class="p-6 text-sm text-muted-foreground">No analysis is associated with this incident.</p>
	{:else}
		<SectionHeading id="analysis-title" title="Analysis" class="shrink-0 border-b px-(--page-inset) py-2">
			{#snippet actions()}
				<MapModeSelects
					bind:detailMode={controller.systemAnalysis.detailMode}
					bind:relationshipMode={controller.systemAnalysis.relationshipMode}
				/>
				<Tooltip.Root>
					<Tooltip.Trigger onclick={controller.systemAnalysis.refreshAll}>
						{#snippet child({ props })}
							<Button {...props} variant="outline" size="sm">Refresh analysis</Button>
						{/snippet}
					</Tooltip.Trigger>
					<Tooltip.Content>Reload the map and timeline entries</Tooltip.Content>
				</Tooltip.Root>
				<Tooltip.Root>
					<Tooltip.Trigger onclick={controller.openInspector}>
						{#snippet child({ props })}
							<Button
								{...props}
								variant="outline"
								size="sm"
								bind:ref={controller.fallbackFocus}
							>
								Map inventory
							</Button>
						{/snippet}
					</Tooltip.Trigger>
					<Tooltip.Content class="max-w-64">
						List the components and relationships in this analysis, with details of the selection
					</Tooltip.Content>
				</Tooltip.Root>
				{#if controller.entryEditor.canEdit}
					<Button variant="outline" size="sm" onclick={() => controller.entryEditor.setCreating()}>
						Add timeline entry
					</Button>
				{/if}
			{/snippet}
		</SectionHeading>

		<div class="min-h-0 flex-1 py-3">
			<SystemAnalysis>
				{#snippet inspector()}
					<AnalysisInspector />
				{/snippet}
			</SystemAnalysis>
		</div>

		<div class="relative h-[35%] min-h-44 shrink-0">
			<IncidentTimeline />
		</div>
	{/if}
{/snippet}

<EventDialog />
