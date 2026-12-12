<script lang="ts">
	import * as Table from "$components/ui/table";
	import {
		bucketReasonText,
		bucketStatusLabel,
		confirmationOutcomeText,
		noticeText,
		overlapPositionText,
		thresholdsText,
		windowLabel,
	} from "$features/services/lib/watch-detail";
	import { formatErrorRate } from "$features/services/lib/watches";
	import type { WatchCheckResult, WatchDetail } from "$lib/api";
	import { formatTime } from "$lib/time";

	type Props = {
		detail: WatchDetail;
	};
	const { detail }: Props = $props();

	const attributes = $derived(detail.attributes);
	const deployment = $derived(attributes.deployment);
	const baseline = $derived(attributes.baseline);
	const read = $derived(attributes.check.providerRead);
	const thresholds = $derived(read?.thresholds);
	const readEligibility = $derived(read?.readEligibility ?? "eligible");

	function clock(value: string | undefined): string {
		return formatTime(value).clock;
	}

	function windowText(start: string, end: string): string {
		return `${formatTime(start).absolute} – ${clock(end)}`;
	}

	function countText(value: number | undefined): string {
		if (value === undefined) {
			return "—";
		}
		return value.toLocaleString(undefined, { maximumFractionDigits: 1 });
	}

	function bucketRate(bucket: WatchCheckResult): string {
		const rate = bucket.values?.errorRatio?.errorRate;
		if (rate === undefined) {
			return "—";
		}
		return formatErrorRate(rate);
	}

	const finishText = $derived.by(() => {
		if (deployment?.finishedAt) {
			return `${formatTime(deployment.finishedAt).absolute} (${deployment.rolloutStatus})`;
		}
		return "Finish unknown";
	});
	const startText = $derived.by(() => {
		if (deployment?.startedAt) {
			return formatTime(deployment.startedAt).absolute;
		}
		return "Start unknown";
	});
	const runsText = $derived.by(() => {
		const start = formatTime(attributes.startsAt).absolute;
		if (!attributes.endsAt) {
			return `From ${start}`;
		}
		const text = `${start} – ${formatTime(attributes.endsAt).absolute}`;
		if (attributes.stopReason) {
			return `${text}, stopped: ${attributes.stopReason}`;
		}
		return text;
	});
	const baselineText = $derived.by(() => {
		const text =
			`${countText(baseline.requests)} requests, ${countText(baseline.errors)} errors, ` +
			`${formatErrorRate(baseline.errorRate)} over ${baseline.readBuckets} of ${baseline.scheduledBuckets} buckets read`;
		if (baseline.readBuckets > 0 && baseline.readBuckets < baseline.scheduledBuckets) {
			return `${text}; the comparison uses the buckets that were read`;
		}
		return text;
	});
</script>

<div class="flex flex-col gap-3 text-xs">
	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
		<dt class="text-muted-foreground">Runs</dt>
		<dd>{runsText}</dd>
		{#if deployment}
			<dt class="text-muted-foreground">Started</dt>
			<dd>{startText}</dd>
			<dt class="text-muted-foreground">Finished</dt>
			<dd>{finishText}</dd>
		{/if}
		<dt class="text-muted-foreground">Windows</dt>
		<dd>{windowLabel(attributes)}</dd>
		<dt class="text-muted-foreground">Baseline</dt>
		<dd>{windowText(attributes.baselineStart, attributes.baselineEnd)}</dd>
		<dt class="text-muted-foreground">Evaluation</dt>
		<dd>
			{windowText(attributes.evaluationStart, attributes.evaluationEnd)}
			{#if attributes.evaluationProvisional}
				(provisional)
			{/if}
		</dd>
		<dt class="text-muted-foreground">Baseline rate</dt>
		<dd>{baselineText}</dd>
		<dt class="text-muted-foreground">Assessed</dt>
		<dd>
			{attributes.evaluation.assessableBuckets} of {attributes.evaluation.scheduledBuckets} evaluation buckets
			({attributes.evaluation.recordedBuckets} recorded)
		</dd>
		{#if attributes.confirmedAt}
			<dt class="text-muted-foreground">Confirmed</dt>
			<dd>
				Regression confirmed by the bucket ending {clock(attributes.confirmedAt)};
				{confirmationOutcomeText(detail, clock)}
			</dd>
		{:else if detail.finding}
			<dt class="text-muted-foreground">Confirmed</dt>
			<dd>
				A regression first confirmed by the bucket ending {clock(detail.finding.confirmedAt)} is no longer
				confirmed after the deployment's timing was corrected; {noticeText(detail.finding)}
			</dd>
		{/if}
		<dt class="text-muted-foreground">Reads</dt>
		<dd>
			{attributes.readsConsumed}
			{#if thresholds}
				of {thresholds.maxReads}
			{/if}
			{#if attributes.firstReadAt}
				· first completed {clock(attributes.firstReadAt)}
			{/if}
		</dd>
		{#if readEligibility !== "eligible"}
			<dt class="text-muted-foreground">Not read</dt>
			<dd class="text-destructive">
				{bucketReasonText(readEligibility)} when the watch was created
			</dd>
		{/if}
		{#if thresholds}
			<dt class="text-muted-foreground">Thresholds</dt>
			<dd>{thresholdsText(thresholds)}</dd>
		{/if}
		{#if detail.overlapping.length > 0}
			<dt class="text-muted-foreground">Overlaps</dt>
			<dd class="flex flex-col">
				{#each detail.overlapping as overlap (overlap.watchId)}
					<span>
						{overlap.versionLabel ?? "A deployment"} at {formatTime(overlap.boundary).absolute},
						{overlapPositionText(overlap.position)}
						<span class="text-muted-foreground">
							· overlapping {clock(overlap.overlapStart)}–{clock(overlap.overlapEnd)}
						</span>
					</span>
				{/each}
			</dd>
		{/if}
		<dt class="text-muted-foreground">Alerts</dt>
		<dd class="flex flex-col">
			{#each detail.alerts as alert (alert.instanceId)}
				<span>
					{alert.title} ({alert.severity}) fired {formatTime(alert.firedAt).absolute}
					{#if alert.endedAt}
						· ended {clock(alert.endedAt)}
					{/if}
				</span>
			{:else}
				<span class="text-muted-foreground">No alert of the service fired during the windows</span>
			{/each}
		</dd>
	</dl>

	<Table.Root>
		<Table.Header>
			<Table.Row>
				<Table.Head>Bucket</Table.Head>
				<Table.Head>Status</Table.Head>
				<Table.Head class="text-right">Requests</Table.Head>
				<Table.Head class="text-right">Errors</Table.Head>
				<Table.Head class="text-right">Rate</Table.Head>
				<Table.Head>Read</Table.Head>
			</Table.Row>
		</Table.Header>
		<Table.Body>
			{#each detail.buckets as bucket (`${bucket.phase}-${bucket.start}`)}
				<Table.Row class={bucket.inWindow ? undefined : "text-muted-foreground"}>
					<Table.Cell>
						<span class="text-muted-foreground">{bucket.phase}</span>
						{clock(bucket.start)}–{clock(bucket.end)}
						{#if !bucket.inWindow}
							<span>· after the evaluation end, not counted</span>
						{/if}
					</Table.Cell>
					<Table.Cell>
						{bucketStatusLabel(bucket.assessment.status)}
						{#if bucket.assessment.reason}
							<span class="text-muted-foreground">
								· {bucketReasonText(bucket.assessment.reason)}
							</span>
						{/if}
					</Table.Cell>
					<Table.Cell class="text-right">
						{countText(bucket.values?.errorRatio?.requests)}
					</Table.Cell>
					<Table.Cell class="text-right">{countText(bucket.values?.errorRatio?.errors)}</Table.Cell>
					<Table.Cell class="text-right">{bucketRate(bucket)}</Table.Cell>
					<Table.Cell>
						{#if bucket.evidence?.requestExploreUrl}
							<a
								class="underline"
								href={bucket.evidence.requestExploreUrl}
								target="_blank"
								rel="noreferrer"
							>
								Open
							</a>
						{/if}
					</Table.Cell>
				</Table.Row>
			{:else}
				<Table.Row>
					<Table.Cell colspan={6} class="text-muted-foreground">No bucket is due yet.</Table.Cell>
				</Table.Row>
			{/each}
		</Table.Body>
	</Table.Root>
</div>
