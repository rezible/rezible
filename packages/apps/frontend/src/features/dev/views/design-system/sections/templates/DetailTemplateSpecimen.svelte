<script lang="ts">
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import { Button } from "$components/ui/button";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import ContextLink from "$components/common/context-link/ContextLink.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timeline from "$components/common/timeline/Timeline.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import {
		detailLifecycleStatus,
		detailLinkedIncident,
		detailOpenedAt,
		detailPublishedAt,
		detailSupportingEvidence,
		detailTimeline,
		detailUpdatedAt,
		templateNow,
	} from "./fixtures";
</script>

<div id="template-detail">
	<PageCanvas contextLabel="Detail template context" padded={false}>
		{#snippet context()}
			<ContextGroup id="detail-context-scope" title="Scope" level={3}>
				<FactList>
					<Fact label="Environment" value="prod-eu-west-1" />
					<Fact label="Service" value="checkout-api" />
					<Fact label="Datastore" value="redis-sessions" />
				</FactList>
			</ContextGroup>

			{#snippet incidentMeta()}
				<StatusBadge status={detailLinkedIncident.status} variant="inline" />
			{/snippet}

			<ContextGroup id="detail-context-incident" title="Linked incident" level={3}>
				<ContextLink
					href="#template-detail"
					reference={detailLinkedIncident.reference}
					title={detailLinkedIncident.title}
					meta={incidentMeta}
				/>
			</ContextGroup>

			<ContextGroup id="detail-context-timeline" title="Timeline" level={3}>
				<Timeline entries={[...detailTimeline]} label="Situation timeline" timestampStyle="clock" />
			</ContextGroup>
		{/snippet}

		<PageHeading
			as="h2"
			title="Checkout API 5xx errors"
			status={detailLifecycleStatus}
			description="Checkout 5xx error rate climbed from 0.1% to 6.4% across eu-west-1."
		>
			{#snippet facts()}
				<ListRowFact>
					<span class="tabular-nums">SIT-412</span>
				</ListRowFact>
				<ListRowFact>
					<span>Opened <Timestamp value={detailOpenedAt} style="short" now={templateNow} /></span>
				</ListRowFact>
				<ListRowFact>
					<span>
						Updated <Timestamp value={detailUpdatedAt} style="relative" now={templateNow} />
					</span>
				</ListRowFact>
			{/snippet}
		</PageHeading>

		<Panel
			as="section"
			aria-labelledby="detail-specimen-panel-title"
			class="group relative flex items-center gap-4 transition-colors duration-150 has-[a:hover]:bg-muted/50 has-[a:focus-visible]:outline-2 has-[a:focus-visible]:outline-offset-2 has-[a:focus-visible]:outline-ring"
		>
			<div class="flex min-w-0 flex-1 flex-col gap-2">
				<h3 id="detail-specimen-panel-title" class="region-label">Interpretation report</h3>
				<a
					href="#template-read-report"
					onclick={(event) => event.preventDefault()}
					class="type-section max-w-[65ch] text-foreground outline-none after:absolute after:inset-0"
				>
					Connection pool exhaustion on redis-sessions aligns with the v2.48.3 config map change
					that lowered maxPoolSize from 64 to 16.
				</a>
				<p class="text-xs text-muted-foreground tabular-nums">
					Published <Timestamp value={detailPublishedAt} style="clock" /> ·
					{detailSupportingEvidence.length} evidence items
				</p>
			</div>
			<RiArrowRightSLine
				class="size-4 shrink-0 text-muted-foreground/60 transition-colors group-hover:text-foreground"
				aria-hidden="true"
			/>
		</Panel>

		<section aria-labelledby="detail-specimen-evidence" class="flex flex-col gap-3">
			<SectionHeading
				id="detail-specimen-evidence"
				level={3}
				class="[&>h3]:type-section"
				title="Supporting evidence"
				count={detailSupportingEvidence.length}
			/>
			<RowList label="Template supporting evidence">
				{#each detailSupportingEvidence as item (item.id)}
					{#snippet facts()}
						<ListRowFact>{item.source}</ListRowFact>
						<ListRowFact>
							<Timestamp value={item.occurredAt} style="clock" />
						</ListRowFact>
					{/snippet}
					<ListRow
						title={item.title}
						href={`#template-evidence-${item.id}`}
						summary={item.summary}
						{facts}
					/>
				{/each}
			</RowList>
		</section>

		<section aria-labelledby="detail-specimen-empty" class="flex flex-col gap-3">
			<SectionHeading
				id="detail-specimen-empty"
				level={3}
				class="[&>h3]:type-section"
				title="Runbook checks"
			/>
			<Panel>
				<EmptyState variant="line" message="No automated checks attached.">
					{#snippet actions()}
						<Button
							variant="outline"
							size="sm"
							href="#template-attach-check"
							onclick={(event) => event.preventDefault()}
						>
							Configure checks
						</Button>
					{/snippet}
				</EmptyState>
			</Panel>
		</section>
	</PageCanvas>
</div>
