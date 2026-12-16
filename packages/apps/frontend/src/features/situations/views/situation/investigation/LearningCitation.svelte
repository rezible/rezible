<script lang="ts">
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import { FlagLearning } from "$features/learnings/components/flag-learning";
	import type { LearningCitationView } from "$features/situations/lib/investigation-outputs";

	type Props = { number: number; learning: LearningCitationView };
	const { number, learning }: Props = $props();
</script>

<div class="flex min-w-0 flex-col gap-0.5 rounded-md border px-3 py-2 text-xs">
	<div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
		<span class="text-muted-foreground tabular-nums">[{number}]</span>
		<span class="font-medium">{learning.kind}</span>
		<StatusBadge status={learning.health} variant="inline" />
		<span class="text-muted-foreground">{learning.scope}</span>
		{#if learning.flaggable}
			<div class="ml-auto">
				<FlagLearning learningId={learning.id} />
			</div>
		{/if}
	</div>
	<p class="whitespace-pre-wrap text-muted-foreground wrap-anywhere">{learning.body}</p>
</div>
