<script lang="ts">
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import ErrorAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { DeploymentView } from "$features/system/components/deployment-view";
	import { MapInspector } from "$features/system/components/map-inspector";
	import { SystemMap } from "$features/system/components/system-map";
	import { initSystemMapViewController } from "./controller.svelte";
	import MapToolbar from "./components/map-toolbar/MapToolbar.svelte";

	const view = initSystemMapViewController();
</script>

<section class="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden" aria-label="System map">
	<MapToolbar />

	{#if view.showingPriorQuery}
		<div
			role="status"
			aria-live="polite"
			class="bg-muted/50 border-border shrink-0 border-b px-(--page-inset) py-2 text-sm"
		>
			Showing previous results for <strong>{view.priorQueryLabel}</strong>
			. Requested filters:
			<strong>{view.requestedQueryLabel}</strong>
			.
		</div>
	{/if}

	{#if view.loaded}
		{#if view.graphQuery.status === "loading"}
			<p
				role="status"
				aria-live="polite"
				class="text-muted-foreground shrink-0 px-(--page-inset) py-2 text-sm"
			>
				Refreshing entities…
			</p>
		{/if}

		{#if view.graphQuery.error}
			<div class="flex shrink-0 items-start gap-2 px-(--page-inset) pt-2">
				<div class="min-w-0 flex-1">
					<ErrorAlert error={view.graphQuery.error} dismissable={false} />
				</div>
				<Button variant="outline" size="sm" onclick={view.refresh}>Retry</Button>
			</div>
		{/if}

		<p
			class="text-muted-foreground flex shrink-0 flex-wrap items-center gap-x-2 px-(--page-inset) py-2 text-xs"
		>
			<span>{view.graphQuery.entityCount} entities shown</span>
			{#if view.hasFilters}
				<Button variant="link" size="inline" onclick={view.clearFilters}>Clear filters</Button>
			{/if}
		</p>
		{#if view.graph.entities.length > 0 && !view.hasArchitecturalEntities}
			<p
				role="status"
				class="bg-muted/30 border-border text-muted-foreground shrink-0 border-y px-(--page-inset) py-2 text-sm"
			>
				No architectural entities are available for the canvas. Use the Inspector to browse the
				supplied entities.
			</p>
		{/if}

		<div class="flex min-h-0 min-w-0 flex-1">
			<!-- Hidden rather than unmounted, so its viewport survives a visit to the deployment view. -->
			<div class="min-h-0 min-w-0 flex-1" class:hidden={view.mapView === "deployment"}>
				<SystemMap
					bind:this={view.mapHandle}
					bind:detailMode={view.detailMode}
					bind:relationshipMode={view.relationshipMode}
					viewControls={false}
					graph={view.graph}
					selection={view.selection}
					onSelectionChange={view.setSelection}
					onExploreDeployment={view.exploreDeployment}
				/>
			</div>
			{#if view.mapView === "deployment"}
				<div class="min-h-0 min-w-0 flex-1">
					<DeploymentView
						graph={view.graph}
						selection={view.selection}
						onSelectionChange={view.setSelection}
						focusTargetId={view.deploymentFocusTargetId}
						onShowInStructure={view.showInStructure}
					/>
				</div>
			{/if}
			{#if view.inspectorOpen}
				<MapInspector
					graph={view.graph}
					selection={view.selection}
					onSelectionChange={view.setSelection}
				/>
			{/if}
		</div>
	{:else if view.graphQuery.status === "error"}
		<div class="grid min-h-0 flex-1 place-items-center p-4">
			<div class="flex w-full max-w-xl flex-col gap-2">
				<ErrorAlert error={view.graphQuery.error} dismissable={false} />
				<Button variant="outline" size="sm" class="self-start" onclick={view.refresh}>Retry</Button>
			</div>
		</div>
	{:else}
		<div
			role="status"
			aria-live="polite"
			class="text-muted-foreground grid min-h-0 flex-1 place-items-center"
		>
			<div class="flex items-center gap-2">
				<Spinner />
				<span>Loading entities…</span>
			</div>
		</div>
	{/if}
</section>
