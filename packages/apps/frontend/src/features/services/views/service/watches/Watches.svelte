<script lang="ts">
	import RiArrowDownSLine from "remixicon-svelte/icons/arrow-down-s-line";
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";

	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import { watchStatusLabel, windowLabel } from "$features/services/lib/watch-detail";
	import type { Watch } from "$lib/api";
	import { formatTime } from "$lib/time";

	import { WatchDetail } from "$features/services/components/watch-detail";
	import { WatchesController } from "./controller.svelte";

	type Props = {
		definitionId: string;
	};
	const { definitionId }: Props = $props();

	const ctrl = new WatchesController(() => definitionId);

	// A deployment is placed at its finish, or its start while the finish is unknown; a standalone watch at its start.
	function deployedAt(watch: Watch): string {
		const deployment = watch.attributes.deployment;
		return formatTime(deployment?.finishedAt ?? deployment?.startedAt ?? watch.attributes.startsAt)
			.absolute;
	}
</script>

{#snippet watchRow(watch: Watch)}
	{@const attributes = watch.attributes}
	{@const status = watchStatusLabel(attributes.status)}
	{@const open = ctrl.openId === watch.id}
	<li class="flex flex-col">
		<button
			type="button"
			class="flex w-full flex-wrap items-center gap-x-3 gap-y-1 py-2 text-left text-xs hover:bg-muted/50"
			aria-expanded={open}
			onclick={() => ctrl.toggle(watch.id)}
		>
			{#if open}
				<RiArrowDownSLine class="size-4 shrink-0" />
			{:else}
				<RiArrowRightSLine class="size-4 shrink-0" />
			{/if}
			<span class="font-medium">{deployedAt(watch)}</span>
			{#if attributes.deployment?.versionLabel}
				<span class="font-mono">{attributes.deployment.versionLabel}</span>
			{/if}
			<Badge variant={status.variant}>{status.label}</Badge>
			<span class="text-muted-foreground">{windowLabel(attributes)}</span>
			<span class="ml-auto text-muted-foreground">
				{attributes.evaluation.assessableBuckets} of {attributes.evaluation.scheduledBuckets} buckets assessed
				·
				{attributes.readsConsumed} reads
				{#if attributes.overlappingChangePointIds.length > 0}
					· overlaps {attributes.overlappingChangePointIds.length}
				{/if}
			</span>
		</button>
		{#if open}
			<div class="pb-3 pl-6">
				<LoadingQueryWrapper query={ctrl.openWatchQuery}>
					{#snippet view(detail)}
						<WatchDetail {detail} />
					{/snippet}
				</LoadingQueryWrapper>
			</div>
		{/if}
	</li>
{/snippet}

<div class="flex flex-col gap-1">
	<span class="text-xs font-medium">Watches</span>
	<LoadingQueryWrapper query={ctrl.watchesQuery}>
		{#snippet view(watches)}
			{#if watches.length === 0}
				<p class="text-xs text-muted-foreground">
					No deployment has created a watch yet. Every matching deployment gets one, whatever it
					finds.
				</p>
			{:else}
				<ul class="flex flex-col divide-y">
					{#each watches as watch (watch.id)}
						{@render watchRow(watch)}
					{/each}
				</ul>
				{#if ctrl.lastPage > 1}
					<div class="flex items-center justify-end gap-2 text-xs text-muted-foreground">
						<span>Page {ctrl.page} of {ctrl.lastPage}</span>
						<Button
							variant="outline"
							size="sm"
							disabled={ctrl.page <= 1}
							onclick={ctrl.previousPage}
						>
							Newer
						</Button>
						<Button
							variant="outline"
							size="sm"
							disabled={ctrl.page >= ctrl.lastPage}
							onclick={ctrl.nextPage}
						>
							Older
						</Button>
					</div>
				{/if}
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
</div>
