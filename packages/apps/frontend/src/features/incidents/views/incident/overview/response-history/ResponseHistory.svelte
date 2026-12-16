<script lang="ts">
	import RiPencilLine from "remixicon-svelte/icons/pencil-line";
	import Panel from "$components/common/panel/Panel.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { Button } from "$components/ui/button";
	import { Skeleton } from "$components/ui/skeleton";
	import type { ResponseHistoryEntry } from "$features/incidents/lib/history";
	import { useIncidentResponse } from "../../response.svelte";
	import { initResponseHistoryController } from "./controller.svelte";
	import RecordActionDialog from "./RecordActionDialog.svelte";

	const history = initResponseHistoryController();
	const response = useIncidentResponse();
</script>

{#snippet historyActions()}
	{#if response.canManage}
		<Button variant="outline" size="sm" onclick={response.openRecordMilestone}>Record milestone</Button>
	{/if}
	<Button variant="outline" size="sm" onclick={history.openActionDialog}>Record action</Button>
{/snippet}

{#snippet entryItem(entry: ResponseHistoryEntry)}
	<li
		class="group relative grid grid-cols-[12px_minmax(0,1fr)_auto] gap-x-3 pb-5 before:absolute before:top-4 before:bottom-0 before:left-[5.5px] before:w-px before:bg-border last:pb-0 last:before:hidden"
	>
		<span class="mt-1.5 size-2 justify-self-center rounded-full {entry.marker}" aria-hidden="true"></span>
		<div class="flex min-w-0 flex-col gap-0.5">
			<div class="flex flex-wrap items-baseline gap-x-2 text-sm">
				<span class="font-medium">{entry.label}</span>
				{#if entry.title}
					<span class="wrap-anywhere">{entry.title}</span>
				{/if}
			</div>
			<p class="flex flex-wrap items-baseline gap-x-1.5 text-xs text-muted-foreground">
				<Timestamp value={entry.at} style="short" />
				{#if entry.recordedBy}
					<span>· {entry.recordedBy}</span>
				{/if}
				{#if entry.result}
					<span class="font-medium text-foreground">· {entry.result}</span>
				{/if}
			</p>
			{#if entry.description}
				<p class="max-w-[65ch] text-sm whitespace-pre-wrap text-muted-foreground">
					{entry.description}
				</p>
			{/if}
		</div>
		{#if entry.milestone && response.canManage}
			{@const milestone = entry.milestone}
			<Button
				variant="ghost"
				size="icon-sm"
				class="opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
				aria-label="Edit {entry.label} milestone"
				onclick={() => response.openEditMilestone(milestone)}
			>
				<RiPencilLine />
			</Button>
		{/if}
	</li>
{/snippet}

<section aria-labelledby="response-history-title" class="flex flex-col gap-3">
	<SectionHeading
		id="response-history-title"
		title="Response history"
		count={history.entries.length || undefined}
		actions={history.entries.length || history.failed ? historyActions : undefined}
	/>
	<Panel>
		{#if history.entries.length}
			<ol aria-label="Response history" class="flex flex-col">
				{#each history.entries as entry (entry.key)}
					{@render entryItem(entry)}
				{/each}
			</ol>
		{:else if !history.loading && !history.failed}
			<EmptyState variant="line" message="Nothing has been recorded yet." actions={historyActions} />
		{/if}

		{#if history.loading}
			<div
				class="mt-4 flex first:mt-0 flex-col gap-2"
				role="status"
				aria-label="Loading actions and decisions"
			>
				<Skeleton class="h-4 w-1/2" />
				<Skeleton class="h-4 w-1/3" />
			</div>
		{:else if history.failed}
			<div
				class="mt-4 flex first:mt-0 items-center justify-between gap-3 text-sm text-destructive"
				role="alert"
			>
				<span>Some recorded actions or decisions could not be loaded.</span>
				<Button variant="outline" size="sm" onclick={history.retry}>Retry</Button>
			</div>
		{/if}

		{#if history.unlistedDecisions}
			<p class="mt-4 text-xs first:mt-0 text-muted-foreground">
				{history.unlistedDecisions} more decisions are recorded in the analysis.
			</p>
		{/if}
	</Panel>
</section>

<RecordActionDialog />
