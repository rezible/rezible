<script lang="ts">
	import RiArrowDownSLine from "remixicon-svelte/icons/arrow-down-s-line";
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";

	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Button } from "$components/ui/button";
	import { healthReasonText, recordedVerdictStatus, ruleText } from "$features/services/lib/health";
	import type { EntityHealthAssessment } from "$lib/api";

	import AssessmentDetail from "../assessment-detail/AssessmentDetail.svelte";
	import { useEntityHealthController } from "../controller.svelte";

	const ctrl = useEntityHealthController();
</script>

{#snippet assessmentRow(assessment: EntityHealthAssessment)}
	{@const attributes = assessment.attributes}
	{@const open = ctrl.openAssessmentId === assessment.id}
	<li class="flex flex-col">
		<button
			type="button"
			class="flex min-h-11 w-full flex-wrap items-center gap-x-3 gap-y-1 py-2 text-left text-xs hover:bg-muted/50"
			aria-expanded={open}
			onclick={() => ctrl.toggleAssessment(assessment.id)}
		>
			{#if open}
				<RiArrowDownSLine class="size-4 shrink-0" />
			{:else}
				<RiArrowRightSLine class="size-4 shrink-0" />
			{/if}
			<Timestamp value={assessment.attributes.evidenceAt} class="font-medium" />
			<span class="font-medium">{attributes.checkName || "Removed check"}</span>
			<StatusBadge status={recordedVerdictStatus(attributes.recordedVerdict)} />
			{#if attributes.reasons.length > 0}
				<span class="text-muted-foreground">{healthReasonText(attributes.reasons[0])}</span>
			{/if}
			<span class="ml-auto text-muted-foreground">
				v{attributes.profileVersion} · {ruleText(attributes.config)}
			</span>
		</button>
		{#if open}
			<div class="pb-3 pl-6">
				<AssessmentDetail assessmentId={assessment.id} />
			</div>
		{/if}
	</li>
{/snippet}

<section class="flex flex-col gap-2" aria-labelledby="health-history-heading">
	<div class="flex flex-col">
		<h4 id="health-history-heading" class="text-[15px] leading-[22px] font-semibold">History</h4>
		<p class="text-xs text-muted-foreground">
			Recorded assessments, newest first. Each verdict is what was recorded at measurement time, with
			the rule then in force; it is not current health.
		</p>
	</div>
	<LoadingQueryWrapper query={ctrl.historyQuery}>
		{#snippet view(assessments)}
			{#if assessments.length === 0}
				<p class="text-xs text-muted-foreground">
					No assessment has been recorded in this environment.
				</p>
			{:else}
				<ul class="flex flex-col divide-y">
					{#each assessments as assessment (assessment.id)}
						{@render assessmentRow(assessment)}
					{/each}
				</ul>
				{#if ctrl.historyLastPage > 1}
					<div class="flex items-center justify-end gap-2 text-xs text-muted-foreground">
						<span>Page {ctrl.historyPageNumber} of {ctrl.historyLastPage}</span>
						<Button
							variant="outline"
							size="sm"
							disabled={ctrl.historyPageNumber <= 1}
							onclick={ctrl.newerHistory}
						>
							Newer
						</Button>
						<Button
							variant="outline"
							size="sm"
							disabled={ctrl.historyPageNumber >= ctrl.historyLastPage}
							onclick={ctrl.olderHistory}
						>
							Older
						</Button>
					</div>
				{/if}
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
</section>
