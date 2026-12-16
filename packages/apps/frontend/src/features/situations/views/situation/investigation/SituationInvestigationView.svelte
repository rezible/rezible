<script lang="ts">
	import ProseText from "$components/common/prose-text/ProseText.svelte";
	import { Button } from "$components/ui/button";
	import { Skeleton } from "$components/ui/skeleton";
	import { Spinner } from "$components/ui/spinner";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import SituationSourceSheet from "$features/situations/components/situation-source-sheet/SituationSourceSheet.svelte";
	import { initSituationInvestigationController } from "./controller.svelte";
	import InvestigationRunNotice from "../InvestigationRunNotice.svelte";
	import InvestigationOutputList from "./InvestigationOutputList.svelte";
	import InvestigationReportSection from "./InvestigationReportSection.svelte";
	import InvestigationContext from "./InvestigationContext.svelte";
	import SituationInvestigationQuestions from "./SituationInvestigationQuestions.svelte";

	const controller = initSituationInvestigationController();
	const investigationAttributes = $derived(controller.run.investigationAttributes);
	const startDisabled = $derived(controller.lifecycle.actionPending || !!controller.run.budgetMessage);
</script>

{#snippet context()}
	<InvestigationContext />
{/snippet}

{#snippet headline()}
	<PageHeading
		title="Investigation"
		description="Evidence, findings and hypotheses gathered for this situation."
	/>
{/snippet}

{#snippet startActions()}
	<Button disabled={startDisabled} onclick={controller.lifecycle.startInvestigation}>
		{#if controller.lifecycle.startPending}
			<Spinner data-icon="inline-start" />
			Starting…
		{:else}
			Start investigation
		{/if}
	</Button>
	{#if controller.run.budgetMessage}
		<p class="text-sm text-muted-foreground">{controller.run.budgetMessage}</p>
	{/if}
{/snippet}

{#snippet investigationDetails()}
	<div class="flex flex-col gap-4">
		{@render headline()}
		<InvestigationRunNotice />
	</div>

	{#if controller.conclusion}
		<section aria-labelledby="conclusion-title" class="flex flex-col gap-2">
			<h2 id="conclusion-title" class="region-label">Conclusion</h2>
			<p class="type-lead max-w-[65ch]">
				<ProseText text={controller.conclusion} />
			</p>
		</section>
	{/if}

	{#if controller.run.reportState.kind === "none"}
		<p class="text-sm text-muted-foreground">
			Findings, hypotheses and the report appear here as the investigation publishes them.
		</p>
	{:else}
		<section aria-labelledby="findings-title" class="flex flex-col gap-3">
			<SectionHeading id="findings-title" title="Findings" count={controller.findings.length} />
			<InvestigationOutputList kind="findings" />
		</section>

		<section aria-labelledby="hypotheses-title" class="flex flex-col gap-3">
			<SectionHeading id="hypotheses-title" title="Hypotheses" count={controller.hypotheses.length} />
			<InvestigationOutputList kind="hypotheses" />
		</section>

		<InvestigationReportSection />
	{/if}
	<SituationInvestigationQuestions />
{/snippet}

{#if !controller.run.investigationId}
	<PageCanvas>
		<EmptyState
			variant="panel"
			message="No investigation yet"
			detail={controller.emptyDescription}
			actions={controller.run.investigationOffer === "start" ? startActions : undefined}
		/>
	</PageCanvas>
{:else if controller.run.investigationUnavailable}
	<PageCanvas>
		<EmptyState
			variant="panel"
			message="Investigation unavailable"
			detail="Investigation details could not be found or are no longer accessible."
		/>
	</PageCanvas>
{:else}
	<PageCanvas context={investigationAttributes ? context : undefined} contextLabel="Investigation context">
		<LoadingQueryWrapper query={controller.run.investigationQuery} feedback="quiet">
			{#snippet loading()}
				{@render headline()}
				<div class="flex flex-col gap-3" aria-label="Loading investigation">
					<Skeleton class="h-14 w-full" />
					<Skeleton class="h-14 w-full" />
					<Skeleton class="h-14 w-full" />
				</div>
			{/snippet}
			{#snippet error()}
				<span>Investigation details could not be loaded.</span>
			{/snippet}
			{#snippet view()}
				{@render investigationDetails()}
			{/snippet}
		</LoadingQueryWrapper>
	</PageCanvas>
{/if}

<SituationSourceSheet target={controller.inspection.target} onClose={controller.inspection.close} />
