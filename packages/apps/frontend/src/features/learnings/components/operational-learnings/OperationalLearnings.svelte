<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";

	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Button } from "$components/ui/button";
	import type { LearningSubject } from "$features/learnings/lib/form";

	import { initOperationalLearningsController } from "./controller.svelte";
	import LearningForm from "./learning-form/LearningForm.svelte";
	import LearningItem from "./learning-item/LearningItem.svelte";

	type Props = { subject: LearningSubject };
	const { subject }: Props = $props();

	// Call sites key the panel by its subject, so the subject read here does not change.
	// svelte-ignore state_referenced_locally
	const ctrl = initOperationalLearningsController(subject);
	const showNewForm = $derived(ctrl.formOpen && !ctrl.superseding);
</script>

<section class="flex flex-col gap-2" aria-label="Operational learnings">
	<div class="flex items-center justify-between gap-2">
		<h4 class="text-xs font-medium uppercase">Learnings</h4>
		{#if ctrl.canAdd && !ctrl.formOpen}
			<Button size="xs" variant="ghost" onclick={ctrl.openNew}>
				<RiAddLine data-icon="inline-start" />
				Add
			</Button>
		{/if}
	</div>

	{#if ctrl.actionError}
		<InlineAlert bind:error={ctrl.actionError} />
	{/if}
	{#if showNewForm}
		<LearningForm />
	{/if}

	<LoadingQueryWrapper query={ctrl.learningsQuery}>
		{#snippet view(learnings)}
			{#if learnings.length === 0 && !showNewForm}
				<p class="text-xs text-muted-foreground">{ctrl.emptyText}</p>
			{/if}
			<div class="flex flex-col divide-y">
				{#each learnings as learning (learning.id)}
					{#if ctrl.superseding?.id === learning.id}
						<div class="py-3">
							<LearningForm />
						</div>
					{:else}
						<LearningItem {learning} />
					{/if}
				{/each}
			</div>
			{#if ctrl.moreCount > 0}
				<p class="text-xs text-muted-foreground">{ctrl.moreCount} more active learnings</p>
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
</section>
