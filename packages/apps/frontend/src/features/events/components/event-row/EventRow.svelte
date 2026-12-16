<script lang="ts">
	import type { Snippet } from "svelte";
	import RiArrowDownSLine from "remixicon-svelte/icons/arrow-down-s-line";
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";
	import { Button } from "$components/ui/button";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import type { StatusPresentation } from "$components/common/status-badge/status";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import type { EventRowPresentation } from "$features/events/lib/presentation";

	type Props = {
		row: EventRowPresentation;
		details?: Snippet;
		/** Start expanded (for specimens or pre-selected events). */
		defaultExpanded?: boolean;
	};

	const { row, details, defaultExpanded = false }: Props = $props();

	const id = $props.id();
	let expanded = $state(false);
	$effect(() => {
		expanded = defaultExpanded;
	});

	const failedStatus: StatusPresentation = {
		label: "Failed",
		tone: "danger",
		icon: RiErrorWarningLine,
	};

	const toggleLabel = $derived(expanded ? "Hide event details" : "Show event details");

	const toggleExpanded = () => {
		expanded = !expanded;
	};
</script>

<li data-slot="event-row" class="@container/event flex flex-col">
	<div class="flex min-h-[52px] items-center gap-2 px-4 py-3">
		{#if details}
			<Button
				variant="ghost"
				size="icon-sm"
				class="-ml-2 shrink-0 text-muted-foreground [&_svg]:size-4"
				aria-expanded={expanded}
				aria-controls={`${id}-details`}
				aria-label={toggleLabel}
				onclick={toggleExpanded}
			>
				{#if expanded}
					<RiArrowDownSLine aria-hidden="true" />
				{:else}
					<RiArrowRightSLine aria-hidden="true" />
				{/if}
			</Button>
		{/if}

		<div
			class="flex min-w-0 flex-1 flex-col gap-1 @min-[480px]/event:flex-row @min-[480px]/event:items-baseline @min-[480px]/event:gap-4"
		>
			<div class="flex shrink-0 items-baseline gap-2 @min-[480px]/event:gap-4">
				<Timestamp
					value={row.occurredAt}
					style="compact"
					class="text-xs text-muted-foreground @min-[480px]/event:w-12"
				/>
				<span
					class="text-xs font-medium text-muted-foreground @min-[480px]/event:w-32 @min-[480px]/event:truncate"
					title={row.kindLabel}
				>
					{row.kindLabel}
				</span>
			</div>

			<div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-3 gap-y-1">
				<span class="min-w-0 text-sm font-medium line-clamp-2">{row.title}</span>
				{#if row.failed}
					<StatusBadge status={failedStatus} variant="inline" />
				{/if}
				{#if row.identifier && !details}
					<code class="font-mono text-xs text-muted-foreground select-all wrap-anywhere">
						{row.identifier}
					</code>
				{/if}
			</div>
		</div>
	</div>

	{#if details && expanded}
		<div id={`${id}-details`} class="border-t bg-background/40 px-4 py-3 @min-[480px]/event:pl-12">
			{#if row.identifier}
				<p class="mb-2 text-xs text-muted-foreground">
					Source ID: <code class="font-mono text-foreground select-all wrap-anywhere">
						{row.identifier}
					</code>
				</p>
			{/if}
			{@render details()}
		</div>
	{/if}
</li>
