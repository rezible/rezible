<script lang="ts">
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { Button } from "$components/ui/button";
	import {
		currentVerdictStatus,
		healthReasonText,
		invalidationText,
		latestEvidenceStanding,
		recordedVerdictStatus,
		ruleText,
		selectorText,
	} from "$features/system/lib/health/health";
	import type { EntityHealthCheckStatus } from "$lib/api";

	import AssessmentDetail from "../assessment-detail/AssessmentDetail.svelte";
	import BucketTable from "../bucket-table/BucketTable.svelte";
	import { useEntityHealthController } from "../controller.svelte";

	type Props = {
		status: EntityHealthCheckStatus;
		asOf: string;
	};
	const { status, asOf }: Props = $props();

	const ctrl = useEntityHealthController();

	const check = $derived(status.check);
	const objective = $derived(check.config.requestErrorRatio);
	const selectors = $derived(objective ? selectorText(objective.read) : undefined);
	const latest = $derived(status.latest);
	const latestEvidence = $derived(latest?.evidence.requestErrorRatio);
	const latestStanding = $derived(
		latest ? latestEvidenceStanding(latest.validUntil, asOf, status.covered) : undefined
	);
	// The check's reasons already say it awaits its first sample.
	const awaitingFirstSample = $derived(status.reasons.includes("awaiting_first_sample"));
	let latestOpen = $state(false);

	function toggleLatest() {
		latestOpen = !latestOpen;
	}
</script>

<article class="flex flex-col gap-2 py-3" aria-label={check.name}>
	<header class="flex flex-wrap items-center gap-x-3 gap-y-1">
		<h3 class="text-sm font-medium">{check.name}</h3>
		<StatusBadge status={currentVerdictStatus(status.verdict)} />
		<span class="text-xs text-muted-foreground">
			{status.covered ? "Covered" : "Not covered"}
		</span>
	</header>

	{#if check.responsibility}
		<p class="text-sm">{check.responsibility}</p>
	{/if}

	{#if status.reasons.length > 0}
		<ul class="flex flex-col text-sm text-muted-foreground">
			{#each status.reasons as reason (reason)}
				<li>{healthReasonText(reason)}</li>
			{/each}
		</ul>
	{/if}

	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
		<dt class="text-muted-foreground">Scope</dt>
		<dd>
			{ctrl.environmentName} · {ctrl.segmentName(check.segmentId)}
			{#if check.attribution}
				<span class="text-muted-foreground">
					· confirmed <Timestamp value={check.attribution.confirmedAt} style="short" />
				</span>
			{/if}
		</dd>
		<dt class="text-muted-foreground">Rule</dt>
		<dd>{ruleText(check.config)}</dd>
		{#if selectors}
			<dt class="text-muted-foreground">Requests</dt>
			<dd class="font-mono wrap-anywhere">{selectors.requests}</dd>
			<dt class="text-muted-foreground">Errors</dt>
			<dd class="font-mono wrap-anywhere">{selectors.errors}</dd>
		{/if}
		{#if check.invalidation}
			<dt class="text-muted-foreground">Binding</dt>
			<dd class="text-status-danger-foreground">
				{invalidationText(check.invalidation)}. It reads nothing until previewed and confirmed again.
			</dd>
		{/if}
		<dt class="text-muted-foreground">Next sample</dt>
		<dd>
			{#if check.nextSampleAt}
				Expected after <Timestamp value={check.nextSampleAt} style="short" />
			{:else}
				None scheduled; the check is not polling
			{/if}
		</dd>
	</dl>

	{#if latest && latestEvidence}
		<section class="flex flex-col gap-2 rounded-md border p-3" aria-label="Latest recorded assessment">
			<div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
				<StatusBadge status={recordedVerdictStatus(latest.recordedVerdict)} />
				<span>Evidence at <Timestamp value={latest.evidenceAt} style="short" /></span>
				<span class="text-muted-foreground">
					{#if latestStanding === "expired"}
						Expired <Timestamp value={latest.validUntil} style="short" />
					{:else if latestStanding === "counts"}
						Counts until <Timestamp value={latest.validUntil} style="short" />
					{:else}
						Not counted toward coverage
					{/if}
				</span>
				{#if status.latestId}
					<Button
						variant="ghost"
						size="sm"
						class="ml-auto"
						aria-expanded={latestOpen}
						onclick={toggleLatest}
					>
						{latestOpen ? "Hide detail" : "Detail"}
					</Button>
				{/if}
			</div>
			{#if latestOpen && status.latestId}
				<AssessmentDetail assessmentId={status.latestId} />
			{:else}
				<BucketTable evidence={latestEvidence} />
			{/if}
		</section>
	{:else if !awaitingFirstSample}
		<p class="text-xs text-muted-foreground">No assessment recorded for this version yet.</p>
	{/if}
</article>
