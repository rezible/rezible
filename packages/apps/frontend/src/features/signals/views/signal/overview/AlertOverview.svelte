<script lang="ts">
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import Avatar from "$components/common/entity-avatar/EntityAvatar.svelte";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import { initAlertOverviewController } from "./controller.svelte";
	import AttentionPanel from "./AttentionPanel.svelte";
	import IdentityLabelsPanel from "./IdentityLabelsPanel.svelte";

	const overview = initAlertOverviewController();
</script>

{#snippet context()}
	<ContextGroup title="Details">
		<FactList>
			{#if overview.rosterId}
				<Fact label="Roster">
					<span class="inline-flex items-center gap-2">
						<Avatar kind="roster" size={20} id={overview.rosterId} />
						{overview.rosterName}
					</span>
				</Fact>
			{:else}
				<Fact label="Roster" fallback="Not set" />
			{/if}
			{#if overview.expressionOrigin}
				<Fact label="Source" value={overview.expressionOrigin} />
			{/if}
		</FactList>
	</ContextGroup>
	<AttentionPanel />
	<IdentityLabelsPanel />
{/snippet}

{#snippet headingFacts()}
	{#if overview.rosterName}
		<ListRowFact>
			<span>{overview.rosterName}</span>
		</ListRowFact>
	{/if}
	{#if overview.groupLabels}
		<ListRowFact>
			<span>Grouped by {overview.groupLabels}</span>
		</ListRowFact>
	{/if}
{/snippet}

{#snippet activityPanel()}
	{#if overview.activity}
		<Panel
			as="section"
			aria-labelledby="signal-activity-title"
			class="group relative flex items-center gap-4 transition-colors duration-150 has-[a:hover]:bg-muted/50 has-[a:focus-visible]:outline-2 has-[a:focus-visible]:outline-offset-2 has-[a:focus-visible]:outline-ring"
		>
			<div class="flex min-w-0 flex-1 flex-col gap-2">
				<h2 id="signal-activity-title" class="region-label">Last 7 days</h2>
				<a
					href={overview.activityHref}
					class="type-section text-foreground outline-none after:absolute after:inset-0"
				>
					{overview.activity.statement}
				</a>
				<dl class="flex flex-wrap gap-x-1.5 gap-y-1 text-xs text-muted-foreground">
					{#each overview.activity.details as detail, index (detail.key)}
						<!-- The separator ends each item, so a wrapped line never starts with one. -->
						<div class="flex gap-1">
							<dt>{detail.label}</dt>
							<dd class="font-medium text-foreground tabular-nums">{detail.value}</dd>
							{#if index < overview.activity.details.length - 1}
								<span aria-hidden="true">·</span>
							{/if}
						</div>
					{/each}
				</dl>
			</div>
			<RiArrowRightSLine
				class="size-4 shrink-0 text-muted-foreground/60 transition-colors group-hover:text-foreground"
				aria-hidden="true"
			/>
		</Panel>
	{/if}
{/snippet}

{#if overview.definition}
	<PageCanvas {context} contextLabel="Signal settings">
		<PageHeading
			title={overview.title}
			status={overview.status}
			description={overview.description || "No description provided."}
			facts={overview.rosterName || overview.groupLabels ? headingFacts : undefined}
		/>

		<LoadingQueryWrapper query={overview.metricsQuery} view={activityPanel} />

		{#if overview.definitionText}
			<section aria-labelledby="signal-definition-title" class="flex flex-col gap-3">
				<SectionHeading id="signal-definition-title" title="Definition" />
				<Panel padding="sm" class="font-mono text-sm whitespace-pre-wrap wrap-anywhere">
					{overview.definitionText}
				</Panel>
			</section>
		{/if}

		{#if overview.expression}
			<section aria-labelledby="signal-query-title" class="flex flex-col gap-3">
				<SectionHeading id="signal-query-title" title="Query" />
				<Panel padding="sm" class="font-mono text-sm whitespace-pre-wrap wrap-anywhere">
					{overview.expression}
				</Panel>
			</section>
		{/if}
	</PageCanvas>
{/if}
