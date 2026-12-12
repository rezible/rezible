<script lang="ts">
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { FlagLearning } from "$features/learnings/components/flag-learning";

	import { CitedLearningController } from "./controller.svelte";

	type Props = { learningId: string };
	const { learningId }: Props = $props();

	const ctrl = new CitedLearningController(() => learningId);
</script>

<LoadingQueryWrapper query={ctrl.learningQuery} feedback="quiet">
	{#snippet view()}
		{#if ctrl.view}
			<div class="flex min-w-0 flex-col gap-0.5 border-l-2 pl-2 text-xs">
				<div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
					<span class="text-muted-foreground">Cites</span>
					<span class="font-medium">{ctrl.view.kind}</span>
					<StatusBadge status={ctrl.view.health} variant="inline" />
				</div>
				<p class="whitespace-pre-wrap wrap-anywhere">{ctrl.view.body}</p>
				{#if ctrl.view.flaggable}
					<div>
						<FlagLearning learningId={ctrl.view.id} />
					</div>
				{/if}
			</div>
		{/if}
	{/snippet}
</LoadingQueryWrapper>
