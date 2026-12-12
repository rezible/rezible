<script lang="ts">
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import * as Card from "$components/ui/card";
	import { LearningForm, LearningItem } from "$features/learnings/components/operational-learnings";
	import { WatchDetail } from "$features/services/components/watch-detail";
	import type { LearningSourceView } from "$features/learnings/lib/evidence";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";

	import { initLearningViewController } from "./controller.svelte";

	const { id }: IdProp = $props();

	const ctrl = initLearningViewController(() => id);

	registerPageDescriptor(() => ({ title: "Learning" }));
</script>

{#snippet source(view: LearningSourceView)}
	{#if view.watchId}
		{@const watchId = view.watchId}
		<button
			type="button"
			class="hover:underline"
			aria-expanded={ctrl.openWatchId === watchId}
			onclick={() => ctrl.toggleWatch(watchId)}
		>
			{view.label}
		</button>
	{:else if view.href}
		<a class="hover:underline" href={view.href}>{view.label}</a>
	{:else}
		<span>{view.label}</span>
	{/if}
{/snippet}

<div class="flex max-w-3xl flex-col gap-4 p-4">
	<Card.Root>
		<Card.Content>
			{#if ctrl.actionError}
				<InlineAlert bind:error={ctrl.actionError} />
			{/if}
			<LoadingQueryWrapper query={ctrl.learningQuery}>
				{#snippet view(learning)}
					{#if ctrl.editing}
						<LearningForm />
					{:else}
						<LearningItem {learning} />
					{/if}
					{#if ctrl.replacementHref}
						<p class="text-sm">
							<a class="hover:underline" href={ctrl.replacementHref}>
								Open the learning that replaced it
							</a>
						</p>
					{/if}
				{/snippet}
			</LoadingQueryWrapper>
		</Card.Content>
	</Card.Root>

	{#if ctrl.contradictionSources.length > 0}
		<Card.Root>
			<Card.Header>
				<Card.Title>Where the contradictions came from</Card.Title>
			</Card.Header>
			<Card.Content>
				<ul class="flex flex-col gap-1 text-sm">
					{#each ctrl.contradictionSources as contradiction (contradiction.source.key)}
						<li class="flex flex-col gap-0.5">
							<span>{contradiction.rationale}</span>
							<span class="text-xs text-muted-foreground">
								Found from {@render source(contradiction.source)}, citing {contradiction.citedCount}
								records
							</span>
						</li>
					{/each}
				</ul>
			</Card.Content>
		</Card.Root>
	{/if}

	{#if ctrl.evidence.length > 0}
		<Card.Root>
			<Card.Header>
				<Card.Title>Supporting evidence</Card.Title>
			</Card.Header>
			<Card.Content>
				<ul class="flex flex-col gap-1 text-sm">
					{#each ctrl.evidence as item (item.key)}
						<li class="flex flex-col gap-1">
							{@render source(item)}
							{#if item.watchId && ctrl.openWatchId === item.watchId}
								<div class="rounded-md border p-2">
									<LoadingQueryWrapper query={ctrl.openWatchQuery}>
										{#snippet view(detail)}
											<WatchDetail {detail} />
										{/snippet}
									</LoadingQueryWrapper>
								</div>
							{/if}
						</li>
					{/each}
				</ul>
			</Card.Content>
		</Card.Root>
	{/if}
</div>
