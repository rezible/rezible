<script lang="ts">
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import {
		healthReasonText,
		recordedVerdictStatus,
		ruleText,
		selectorText,
	} from "$features/system/lib/health/health";
	import type { EntityHealthAssessmentDetail } from "$lib/api";

	import BucketTable from "../bucket-table/BucketTable.svelte";
	import { useEntityHealthController } from "../controller.svelte";
	import { AssessmentDetailController } from "./controller.svelte";

	type Props = {
		assessmentId: string;
	};
	const { assessmentId }: Props = $props();

	const health = useEntityHealthController();
	const ctrl = new AssessmentDetailController(() => assessmentId);
</script>

{#snippet detailView(detail: EntityHealthAssessmentDetail)}
	{@const attributes = detail.attributes}
	{@const objective = attributes.config.requestErrorRatio}
	{@const evidence = attributes.evidence.requestErrorRatio}
	{@const sources = detail.sources}
	<div class="flex flex-col gap-3 text-xs">
		<p class="text-muted-foreground">
			Recorded at measurement time with the rule then in force. Later edits and expiry do not change it.
		</p>
		<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
			<dt class="text-muted-foreground">Verdict</dt>
			<dd><StatusBadge status={recordedVerdictStatus(attributes.recordedVerdict)} /></dd>
			{#if attributes.reasons.length > 0}
				<dt class="text-muted-foreground">Reasons</dt>
				<dd>
					{#each attributes.reasons as reason, index (reason)}
						{#if index > 0}
							·
						{/if}
						{healthReasonText(reason)}
					{/each}
				</dd>
			{/if}
			<dt class="text-muted-foreground">Evidence</dt>
			<dd>
				<span>{attributes.sufficient ? "Sufficient" : "Insufficient"}</span>
				<span>· at <Timestamp value={attributes.evidenceAt} /></span>
				<span>· recorded <Timestamp value={attributes.recordedAt} /></span>
				<span>· counted until <Timestamp value={attributes.validUntil} /></span>
			</dd>
			<dt class="text-muted-foreground">Rule then</dt>
			<dd>{ruleText(attributes.config)} (profile version {attributes.profileVersion})</dd>
			<dt class="text-muted-foreground">Scope then</dt>
			<dd>{health.segmentName(attributes.segmentId)}</dd>
			{#if objective}
				{@const selectors = selectorText(objective.read)}
				<dt class="text-muted-foreground">Requests</dt>
				<dd class="font-mono wrap-anywhere">{selectors.requests}</dd>
				<dt class="text-muted-foreground">Errors</dt>
				<dd class="font-mono wrap-anywhere">{selectors.errors}</dd>
			{/if}
			{#if sources}
				<dt class="text-muted-foreground">Datasource</dt>
				<dd class="font-mono wrap-anywhere">{sources.datasource}</dd>
				{#if sources.requestQuery}
					<dt class="text-muted-foreground">Request query</dt>
					<dd class="flex flex-col gap-0.5">
						<code class="wrap-anywhere">{sources.requestQuery}</code>
						{#if sources.requestExploreUrl}
							<a
								class="w-fit underline"
								href={sources.requestExploreUrl}
								target="_blank"
								rel="noreferrer"
							>
								Open in provider
							</a>
						{/if}
					</dd>
				{/if}
				{#if sources.errorQuery}
					<dt class="text-muted-foreground">Error query</dt>
					<dd class="flex flex-col gap-0.5">
						<code class="wrap-anywhere">{sources.errorQuery}</code>
						{#if sources.errorExploreUrl}
							<a
								class="w-fit underline"
								href={sources.errorExploreUrl}
								target="_blank"
								rel="noreferrer"
							>
								Open in provider
							</a>
						{/if}
					</dd>
				{/if}
			{:else}
				<dt class="text-muted-foreground">Sources</dt>
				<dd>No provider read was sent</dd>
			{/if}
		</dl>
		{#if evidence}
			<BucketTable {evidence} />
		{/if}
	</div>
{/snippet}

<LoadingQueryWrapper query={ctrl.detailQuery}>
	{#snippet view(detail)}
		{@render detailView(detail)}
	{/snippet}
</LoadingQueryWrapper>
