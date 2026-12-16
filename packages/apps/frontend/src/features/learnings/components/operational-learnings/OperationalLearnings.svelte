<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";

	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Button } from "$components/ui/button";
	import type { LearningSubject } from "$features/learnings/lib/form";
	import type { OperationalLearning } from "$lib/api";

	import { initOperationalLearningsController } from "./controller.svelte";
	import LearningForm from "./learning-form/LearningForm.svelte";
	import LearningItem from "./learning-item/LearningItem.svelte";

	type Props = {
		subject: LearningSubject;
		/** `section` renders a page section with a section heading and a bordered list; `compact` suits side panels. */
		layout?: "compact" | "section";
	};
	const { subject, layout = "compact" }: Props = $props();

	// Call sites key the panel by its subject, so the subject read here does not change.
	// svelte-ignore state_referenced_locally
	const ctrl = initOperationalLearningsController(subject);
	const showNewForm = $derived(ctrl.formOpen && !ctrl.superseding);
	const showAdd = $derived(ctrl.canAdd && !ctrl.formOpen);
</script>

{#snippet sectionActions()}
	{#if showAdd}
		<Button size="sm" variant="outline" onclick={ctrl.openNew}>
			<RiAddLine data-icon="inline-start" />
			Add learning
		</Button>
	{/if}
{/snippet}

{#snippet learningEntries(learnings: OperationalLearning[], itemClass: string)}
	{#each learnings as learning (learning.id)}
		<div class={itemClass}>
			{#if ctrl.superseding?.id === learning.id}
				<div class="py-3">
					<LearningForm />
				</div>
			{:else}
				<LearningItem {learning} />
			{/if}
		</div>
	{/each}
{/snippet}

{#if layout === "section"}
	<section class="flex flex-col gap-3" aria-labelledby="operational-learnings-title">
		<SectionHeading id="operational-learnings-title" title="Learnings" actions={sectionActions} />

		{#if ctrl.actionError}
			<InlineAlert bind:error={ctrl.actionError} />
		{/if}
		{#if showNewForm}
			<Panel>
				<LearningForm />
			</Panel>
		{/if}

		<LoadingQueryWrapper query={ctrl.learningsQuery}>
			{#snippet view(learnings)}
				{#if learnings.length === 0 && !showNewForm}
					<Panel>
						<EmptyState variant="line" message={ctrl.emptyText} />
					</Panel>
				{:else if learnings.length > 0}
					<Panel padding="none" class="flex flex-col divide-y">
						{@render learningEntries(learnings, "px-4")}
					</Panel>
				{/if}
				{#if ctrl.moreCount > 0}
					<p class="text-xs text-muted-foreground">{ctrl.moreCount} more active learnings</p>
				{/if}
			{/snippet}
		</LoadingQueryWrapper>
	</section>
{:else}
	<section class="flex flex-col gap-2" aria-label="Operational learnings">
		<div class="flex items-center justify-between gap-2">
			<h4 class="text-xs font-medium uppercase">Learnings</h4>
			{#if showAdd}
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
					{@render learningEntries(learnings, "")}
				</div>
				{#if ctrl.moreCount > 0}
					<p class="text-xs text-muted-foreground">{ctrl.moreCount} more active learnings</p>
				{/if}
			{/snippet}
		</LoadingQueryWrapper>
	</section>
{/if}
