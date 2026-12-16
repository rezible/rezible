<script lang="ts">
	import ProseText from "$components/common/prose-text/ProseText.svelte";
	import { Button } from "$components/ui/button";
	import { Skeleton } from "$components/ui/skeleton";
	import { Spinner } from "$components/ui/spinner";
	import Panel from "$components/common/panel/Panel.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import type { StatusPresentation } from "$components/common/status-badge/status";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import {
		followUpPendingStatus,
		provisionalStatus,
		type InvestigationLine,
	} from "$features/situations/lib/status";
	import RiArrowRightLine from "remixicon-svelte/icons/arrow-right-line";
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import InvestigationRetry from "../InvestigationRetry.svelte";
	import InvestigationRunNotice from "../InvestigationRunNotice.svelte";
	import { useSituationOverviewController } from "./controller.svelte";

	const controller = useSituationOverviewController();
	const understanding = $derived(controller.understanding);

	type PublishedMeta = { publishedAt: string; references: number; statuses: StatusPresentation[] };

	/** Run, provisional and follow-up states shown after the published report's metadata. */
	const publishedStatuses = $derived.by(() => {
		const statuses: StatusPresentation[] = [];
		if (understanding.kind !== "investigation") {
			return statuses;
		}
		if (understanding.showRunStatus) {
			statuses.push(understanding.run);
		}
		if (understanding.report.kind === "published" && understanding.report.provisional) {
			statuses.push(provisionalStatus);
		}
		if (understanding.pendingFollowUp) {
			statuses.push(followUpPendingStatus);
		}
		return statuses;
	});
</script>

{#snippet skeletonLines()}
	<div class="flex flex-col gap-2" aria-label="Loading current understanding">
		<Skeleton class="h-5 w-4/5" />
		<Skeleton class="h-5 w-3/5" />
	</div>
{/snippet}

{#snippet investigationActions(href: string)}
	<div class="flex flex-wrap items-start gap-3">
		<Button size="sm" variant="outline" {href}>
			View investigation
			<RiArrowRightLine aria-hidden="true" />
		</Button>
		<InvestigationRetry />
	</div>
{/snippet}

{#snippet startButton(budgetUsed: boolean)}
	<Button
		disabled={controller.lifecycle.actionPending || budgetUsed}
		onclick={controller.lifecycle.startInvestigation}
	>
		{#if controller.lifecycle.startPending}
			<Spinner data-icon="inline-start" />
			Starting…
		{:else}
			Start investigation
		{/if}
	</Button>
{/snippet}

{#snippet retryLine(message: string, retry: () => void)}
	<div role="alert" class="flex flex-wrap items-center gap-3 text-sm">
		<span>{message}</span>
		<Button variant="outline" size="sm" onclick={retry}>Retry</Button>
	</div>
{/snippet}

{#snippet lineText(line: InvestigationLine)}
	<p class="text-sm text-muted-foreground">
		{line.message}
		{#if line.at}
			<Timestamp value={line.at} />{line.messageEnd}
		{/if}
	</p>
{/snippet}

{#snippet refreshFailedLine(retry: () => void)}
	<div role="status" class="flex items-center gap-3 text-xs text-muted-foreground">
		<span>Refresh failed. Showing previously loaded details.</span>
		<Button variant="ghost" size="sm" onclick={retry}>Retry</Button>
	</div>
{/snippet}

{#snippet publishedMeta(meta: PublishedMeta)}
	<p class="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-muted-foreground">
		<span>Published <Timestamp value={meta.publishedAt} style="short" /></span>
		{#if meta.references > 0}
			<span aria-hidden="true">·</span>
			<span class="tabular-nums">
				{meta.references}
				{meta.references === 1 ? "evidence reference" : "evidence references"}
			</span>
		{/if}
		{#each meta.statuses as status (status.label)}
			<span aria-hidden="true">·</span>
			<StatusBadge {status} variant="inline" />
		{/each}
	</p>
{/snippet}

{#if understanding.kind === "investigation" && understanding.report.kind === "published"}
	{@const report = understanding.report}
	<!-- The report link's overlay covers the panel. Buttons and times sit above it so they keep their own clicks
	     and hover titles; isolate keeps that stacking inside the panel. -->
	<Panel
		as="section"
		aria-labelledby="understanding-title"
		class="group relative isolate flex items-center gap-4 transition-colors duration-150 has-[a[data-report-link]:hover]:bg-muted/50 has-[a[data-report-link]:focus-visible]:outline-2 has-[a[data-report-link]:focus-visible]:outline-offset-2 has-[a[data-report-link]:focus-visible]:outline-ring [&_button]:relative [&_time]:relative [&_time]:z-1"
	>
		<div class="flex min-w-0 flex-1 flex-col gap-2">
			<h2 id="understanding-title" class="region-label">Interpretation report</h2>
			<InvestigationRunNotice
				class="border-0 bg-transparent p-0"
				headline={understanding.showRunHeadline}
			/>
			<a
				data-report-link
				href={understanding.href}
				class="type-lead max-w-[65ch] text-foreground outline-none after:absolute after:inset-0"
			>
				{#if report.summary}
					<ProseText text={report.summary} />
				{:else}
					This report has no summary. Read the full report.
				{/if}
			</a>
			{@render publishedMeta({
				publishedAt: report.attributes.createdAt,
				references: report.attributes.references.length,
				statuses: publishedStatuses,
			})}
			{#if understanding.refreshFailed}
				{@render refreshFailedLine(controller.run.retryInvestigation)}
			{:else if report.refreshFailed}
				{@render refreshFailedLine(controller.run.retryReport)}
			{/if}
			<InvestigationRetry />
		</div>
		<RiArrowRightSLine
			class="size-4 shrink-0 text-muted-foreground/60 transition-colors group-hover:text-foreground"
			aria-hidden="true"
		/>
	</Panel>
{:else}
	<Panel as="section" aria-labelledby="understanding-title" class="flex flex-col gap-3">
		<h2 id="understanding-title" class="region-label">Interpretation report</h2>
		{#if understanding.kind === "loading"}
			{@render skeletonLines()}
		{:else if understanding.kind === "none"}
			{@render lineText(understanding.line)}
			{#if understanding.offer === "start"}
				<div>{@render startButton(!!understanding.budgetMessage)}</div>
			{/if}
			{#if understanding.budgetMessage}
				<p class="text-sm text-muted-foreground">{understanding.budgetMessage}</p>
			{/if}
		{:else if understanding.kind === "unavailable"}
			<p class="text-sm text-muted-foreground">The investigation is unavailable.</p>
		{:else if understanding.kind === "error"}
			{@render retryLine("The investigation could not be loaded.", controller.run.retryInvestigation)}
		{:else}
			{@const report = understanding.report}
			<InvestigationRunNotice
				class="border-0 bg-transparent p-0"
				headline={understanding.showRunHeadline}
			/>
			{#if report.kind === "loading"}
				{@render skeletonLines()}
			{:else if report.kind === "unavailable"}
				<p class="text-sm text-muted-foreground">The latest report is unavailable.</p>
				{@render investigationActions(understanding.href)}
			{:else if report.kind === "error"}
				{@render retryLine("The latest report could not be loaded.", controller.run.retryReport)}
			{:else if report.kind !== "published"}
				{@render lineText(understanding.noReportLine)}
				{@render investigationActions(understanding.href)}
			{/if}
		{/if}
	</Panel>
{/if}
