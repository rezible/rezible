<script lang="ts">
	import type { Snippet } from "svelte";
	import RiArrowDownSLine from "remixicon-svelte/icons/arrow-down-s-line";
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import type { EventRowPresentation } from "$features/events/lib/presentation";

	type Props = {
		row: EventRowPresentation;
		details?: Snippet;
	};

	const { row, details }: Props = $props();

	const id = $props.id();
	let expanded = $state(false);

	const toggleLabel = $derived(expanded ? "Hide event details" : "Show event details");

	const toggleExpanded = () => {
		expanded = !expanded;
	};
</script>

<li data-slot="event-row" class="flex flex-col">
	<div class="flex min-h-[60px] items-start gap-2 px-4 py-3">
		{#if details}
			<Button
				variant="ghost"
				size="icon-xs"
				class="-my-1 -ml-2 shrink-0 text-muted-foreground"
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

		<div class="flex min-w-0 flex-1 flex-col gap-1">
			<div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
				<div class="flex min-w-0 flex-wrap items-center gap-2">
					<Badge variant="neutral">{row.kindLabel}</Badge>
					<span class="min-w-0 text-sm font-medium wrap-anywhere">{row.title}</span>
					{#if row.failed}
						<Badge variant="destructive">Failed</Badge>
					{/if}
				</div>
				<Timestamp value={row.occurredAt} style="compact" class="text-xs text-muted-foreground" />
			</div>
			{#if row.identifier}
				<span class="font-mono text-xs text-muted-foreground wrap-anywhere">{row.identifier}</span>
			{/if}
		</div>
	</div>

	{#if details && expanded}
		<div id={`${id}-details`} class="border-t px-4 py-3">
			{@render details()}
		</div>
	{/if}
</li>
