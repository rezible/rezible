<script lang="ts">
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import { Input } from "$components/ui/input";
	import type { OperationalLearning } from "$lib/api";

	import {
		learningHealth,
		learningKindLabel,
		learningOriginLabel,
		learningScopeLabel,
	} from "$features/learnings/lib/learning";

	import { useLearningActions } from "../controller.svelte";

	type Props = { learning: OperationalLearning };
	const { learning }: Props = $props();

	const ctrl = useLearningActions();

	const attributes = $derived(learning.attributes);
	const health = $derived(learningHealth(attributes));
	const retiring = $derived(ctrl.retiringId === learning.id);
	const review = $derived(attributes.pendingReview);
	const flaggedBy = $derived(review?.flaggedByName);
	const proposedReplacement = $derived(attributes.proposedReplacement);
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

	<div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
		<span>
			Verified <Timestamp value={attributes.lastVerifiedAt} />
		</span>
		{#if attributes.confirmedAt}
			<span>
				Confirmed <Timestamp value={attributes.confirmedAt} />
			</span>
		{/if}
		{#if attributes.corroborationCount > 0}
			<span>{attributes.corroborationCount} supporting observations</span>
		{/if}
		{#if attributes.playbook}
			<span>Playbook: {attributes.playbook.title}</span>
		{/if}
	</div>

	{#if active && retiring}
		<form
			class="flex flex-wrap items-center gap-2"
			onsubmit={(event) => {
				event.preventDefault();
				ctrl.retire();
			}}
		>
			<Input
				class="h-8 min-w-48 flex-1"
				placeholder="Why it no longer holds (optional)"
				aria-label="Reason for retiring"
				bind:value={ctrl.retireReason}
			/>
			<Button type="submit" size="sm" variant="destructive" disabled={ctrl.acting}>Retire</Button>
			<Button type="button" size="sm" variant="ghost" onclick={ctrl.cancelRetire}>Cancel</Button>
		</form>
	{:else if active}
		<div class="flex flex-wrap gap-1">
			<Button size="xs" variant="outline" disabled={ctrl.acting} onclick={() => ctrl.confirm(learning)}>
				Still true
			</Button>
			{#if proposedReplacement}
				<Button
					size="xs"
					variant="ghost"
					disabled={ctrl.acting}
					title={proposedReplacement}
					onclick={() => ctrl.acceptProposed(learning)}
				>
					Accept new finding
				</Button>
			{/if}
			<Button size="xs" variant="ghost" onclick={() => ctrl.openSupersede(learning)}>Edit</Button>
			<Button size="xs" variant="ghost" onclick={() => ctrl.startRetire(learning)}>Retire</Button>
		</div>
	{/if}
</article>
