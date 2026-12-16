<script lang="ts">
	import ClosedReviewBanner from "../review/ClosedReviewBanner.svelte";
	import ReviewPanel from "../review/ReviewPanel.svelte";
	import ReviewDraft from "./review-draft/ReviewDraft.svelte";
	import FollowUpTasks from "./follow-up-tasks/FollowUpTasks.svelte";
	import "./styles.css";
	import { useIncidentView } from "$features/incidents/views/incident";

	import { useIncidentCollaboration } from "$features/incidents/views/incident/collaboration.svelte";

	import FieldEditorWrapper from "./field-editor/FieldEditorWrapper.svelte";
	import LoadingIndicator from "$src/components/layout/loading-indicator/LoadingIndicator.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import { Button } from "$components/ui/button";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { initIncidentReportController } from "./controller.svelte";

	const incident = useIncidentView();
	const collab = useIncidentCollaboration();
	const report = initIncidentReportController();

	const docSessionQuery = $derived(incident.retrospectiveDocumentSessionQuery);
</script>

{#snippet errorWithRetry(message: string, retryFn: () => void)}
	<div
		class="mb-4 flex items-center justify-between gap-3 rounded-md border border-destructive p-3 text-sm text-destructive"
		role="alert"
	>
		<span>{message}</span>
		<Button variant="outline" size="sm" onclick={retryFn}>Retry</Button>
	</div>
{/snippet}

{#snippet reportPanel()}
	<!-- Fills the main column so the report scrolls inside its frame. -->
	<Panel padding="none" class="flex min-h-0 min-w-0 flex-1 flex-col p-2">
		<div class="flex min-h-0 flex-col gap-4 overflow-y-auto p-4 [scrollbar-width:thin] *:shrink-0">
			{#if !incident.retrospective}
				<p class="rounded-md border border-border p-6 text-sm text-muted-foreground">
					No report is associated with this incident.
				</p>
			{:else if !!collab.provider}
				{#if collab.error}
					{@render errorWithRetry(collab.error.message, collab.retry)}
				{/if}

				{#if !collab.initialSynced}
					<p class="mb-3 text-xs text-muted-foreground" role="status">Connecting...</p>
				{:else if collab.status === "disconnected"}
					{@render errorWithRetry("Report connection lost.", collab.retry)}
				{/if}

				{#each report.sections as section (section.field)}
					<div id={section.field}>
						<FieldEditorWrapper {section} />
					</div>
				{/each}
			{:else if collab.error}
				{@render errorWithRetry(collab.error.message, collab.retry)}
			{:else}
				<div class="flex items-center gap-4">
					<LoadingIndicator />
					<span>Loading document...</span>
				</div>
			{/if}
		</div>
	</Panel>
{/snippet}

{#snippet details()}
	<div class="flex flex-col gap-5 divide-y [&>*:not(:last-child)]:pb-5">
		<ReviewPanel />
		<ReviewDraft />
		<FollowUpTasks />
		<div class="flex flex-col gap-3">
			<h2 class="region-label">In this report</h2>
			<nav class="flex flex-col gap-2">
				{#each report.sections as section (section.field)}
					<a href={`#${section.field}`} class="text-sm text-muted-foreground hover:text-foreground">
						{section.title}
					</a>
				{/each}
			</nav>
		</div>
	</div>
{/snippet}

<PageCanvas context={report.showsDetails ? details : undefined} contextLabel="Report details">
	<LoadingQueryWrapper query={incident.retrospectiveQuery}>
		{#snippet view()}
			<ClosedReviewBanner content="report" />
			{#if !incident.retrospectiveDocumentId}
				{@render errorWithRetry(
					"The report document is unavailable.",
					incident.retrospectiveQuery.refetch
				)}
			{:else}
				<LoadingQueryWrapper query={docSessionQuery} feedback="quiet">
					{#snippet loading()}
						<div class="flex items-center gap-3 p-4">
							<LoadingIndicator />
							<span>Loading report access…</span>
						</div>
					{/snippet}
					{#snippet error()}
						<span>Unable to load report access.</span>
					{/snippet}
					{#snippet view()}
						{#if report.canView}
							{@render reportPanel()}
						{:else}
							<p
								class="rounded-md border border-destructive p-4 text-sm text-destructive"
								role="alert"
							>
								You do not have access to this report.
							</p>
						{/if}
					{/snippet}
				</LoadingQueryWrapper>
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
</PageCanvas>
