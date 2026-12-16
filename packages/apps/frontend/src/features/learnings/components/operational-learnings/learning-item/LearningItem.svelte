<script lang="ts">
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { Badge } from "$components/ui/badge";
	import type { OperationalLearning } from "$lib/api";

	import {
		learningHealth,
		learningKindLabel,
		learningOriginLabel,
		learningScopeLabel,
	} from "$features/learnings/lib/learning";

	import LearningActions from "../learning-actions/LearningActions.svelte";
	import LearningReview from "../learning-review/LearningReview.svelte";

	type Props = { learning: OperationalLearning };
	const { learning }: Props = $props();

	const attributes = $derived(learning.attributes);
	const health = $derived(learningHealth(attributes));
	// A superseded or retired learning, shown on its own page, has nothing left to decide.
	const active = $derived(attributes.status === "active");
</script>

<article class="flex flex-col gap-1.5 py-3 text-sm">
	<div class="flex flex-wrap items-center gap-1.5">
		<Badge variant="outline">{learningKindLabel(attributes.kind)}</Badge>
		<StatusBadge status={health} variant="inline" />
		<span class="text-xs text-muted-foreground">{learningOriginLabel(attributes.origin)}</span>
		<span class="text-xs text-muted-foreground">{learningScopeLabel(attributes)}</span>
	</div>

	<p class="whitespace-pre-wrap wrap-anywhere">{attributes.body}</p>
	{#if attributes.applicabilityConditions}
		<p class="text-xs text-muted-foreground wrap-anywhere">
			Applies when {attributes.applicabilityConditions}
		</p>
	{/if}

	{#if attributes.openContradictions.length > 0}
		<ul
			class="flex flex-col gap-1 border-l-2 border-destructive/60 pl-2 text-xs"
			aria-label="Contradicting evidence"
		>
			{#each attributes.openContradictions as contradiction (contradiction.id)}
				<li class="flex flex-col gap-0.5">
					<span class="wrap-anywhere">
						<span class="text-muted-foreground">
							Contradicted <Timestamp value={contradiction.createdAt} />:
						</span>
						{contradiction.rationale}
					</span>
					{#if contradiction.proposedBody}
						<span class="text-muted-foreground wrap-anywhere">
							Proposed: {contradiction.proposedBody}
						</span>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}

	<LearningReview {learning} />

	<div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
		<span>
			Verified <Timestamp value={attributes.lastVerifiedAt} style="relative" />
		</span>
		{#if attributes.confirmedAt}
			<span>
				Confirmed <Timestamp value={attributes.confirmedAt} style="relative" />
			</span>
		{/if}
		{#if attributes.corroborationCount > 0}
			<span>
				{attributes.corroborationCount}
				{attributes.corroborationCount === 1 ? "supporting observation" : "supporting observations"}
			</span>
		{/if}
		{#if attributes.playbook}
			<span>Playbook: {attributes.playbook.title}</span>
		{/if}
	</div>

	{#if active}
		<LearningActions {learning} />
	{/if}
</article>
