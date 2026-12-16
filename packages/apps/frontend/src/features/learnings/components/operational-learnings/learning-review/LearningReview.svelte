<script lang="ts">
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import type { OperationalLearning } from "$lib/api";

	type Props = { learning: OperationalLearning };
	const { learning }: Props = $props();

	const review = $derived(learning.attributes.pendingReview);
	const flaggedBy = $derived(review?.flaggedByName);
</script>

{#if flaggedBy}
	<div class="flex flex-col gap-0.5 border-l-2 border-destructive/60 pl-2 text-xs" aria-label="Flag">
		<span class="wrap-anywhere">
			<span class="text-muted-foreground">Flagged wrong or stale by {flaggedBy}:</span>
			{review?.flagRationale ?? "no reason given"}
		</span>
		{#if review?.flagProposedBody}
			<span class="text-muted-foreground wrap-anywhere">Proposed: {review.flagProposedBody}</span>
		{/if}
	</div>
{/if}
{#if review}
	<p class="text-xs text-muted-foreground">
		Waiting for review in Home since <Timestamp value={review.createdAt} />
	</p>
{/if}
