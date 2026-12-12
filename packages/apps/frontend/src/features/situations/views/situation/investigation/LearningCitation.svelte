<script lang="ts">
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import { FlagLearning } from "$features/learnings/components/flag-learning";
	import type { LearningCitationView } from "$features/situations/lib/investigation-outputs";

	type Props = { number: number; learning: LearningCitationView };
	const { number, learning }: Props = $props();
</script>

<div class="flex min-w-0 flex-col gap-0.5 text-xs">
	<div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
		<span class="tabular-nums text-muted-foreground">[{number}]</span>
		<span class="font-medium">{learning.kind}</span>
		<StatusBadge status={learning.health} variant="inline" />
		<span class="text-muted-foreground">{learning.scope}</span>
	</div>
	<p class="whitespace-pre-wrap wrap-anywhere">{learning.body}</p>
	{#if learning.flaggable}
		<div>
			<FlagLearning learningId={learning.id} />
		</div>
	{/if}
</div>
