<script lang="ts">
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import Avatar from "$components/common/entity-avatar/EntityAvatar.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import { initAlertOverviewController } from "./controller.svelte";
	import AttentionPanel from "./AttentionPanel.svelte";
	import IdentityLabelsPanel from "./IdentityLabelsPanel.svelte";

	const overview = initAlertOverviewController();
</script>

{#snippet settings()}
	<AttentionPanel />
	<IdentityLabelsPanel />
{/snippet}

{#snippet metricsPeriod()}
	<span class="text-xs text-muted-foreground">Last 7 days</span>
{/snippet}

{#snippet metricsList()}
	<dl class="divide-y rounded-lg border bg-card">
		{#each overview.metricRows as metric (metric.key)}
			<div class="flex items-baseline justify-between gap-4 px-3 py-2">
				<dt class="text-sm text-muted-foreground">{metric.label}</dt>
				<dd class="text-sm font-medium tabular-nums">{metric.value}</dd>
			</div>
		{/each}
	</dl>
{/snippet}

{#if overview.definition}
	<PageCanvas context={settings} contextLabel="Signal settings">
		<header class="flex flex-col gap-3">
			<h1 class="text-[28px] leading-9 font-semibold tracking-tight wrap-anywhere">
				{overview.title}
			</h1>
			{#if overview.description}
				<p
					class="max-w-[72ch] text-[15px] leading-6 whitespace-pre-wrap text-muted-foreground wrap-anywhere"
				>
					{overview.description}
				</p>
			{:else}
				<p class="text-sm text-muted-foreground">No description provided.</p>
			{/if}
		</header>

		<section aria-labelledby="signal-activity-title" class="flex flex-col gap-2">
			<SectionHeading id="signal-activity-title" title="Activity" actions={metricsPeriod} />
			<LoadingQueryWrapper query={overview.metricsQuery} view={metricsList} />
		</section>

		{#if overview.definitionText}
			<section aria-labelledby="signal-definition-title" class="flex flex-col gap-2">
				<SectionHeading id="signal-definition-title" title="Definition" />
				<p
					class="rounded-lg border bg-card px-3 py-2 font-mono text-sm whitespace-pre-wrap wrap-anywhere"
				>
					{overview.definitionText}
				</p>
			</section>
		{/if}

		{#if overview.expression}
			<section aria-labelledby="signal-query-title" class="flex flex-col gap-2">
				<SectionHeading id="signal-query-title" title="Query" />
				<p
					class="rounded-lg border bg-card px-3 py-2 font-mono text-sm whitespace-pre-wrap wrap-anywhere"
				>
					{overview.expression}
				</p>
			</section>
		{/if}

		{#if overview.rosterId}
			<section aria-labelledby="signal-roster-title" class="flex flex-col gap-2">
				<SectionHeading id="signal-roster-title" title="Roster" />
				<div class="flex items-center gap-2">
					<Avatar kind="roster" size={24} id={overview.rosterId} />
					<span class="text-sm font-medium">{overview.rosterName}</span>
				</div>
			</section>
		{/if}
	</PageCanvas>
{/if}
