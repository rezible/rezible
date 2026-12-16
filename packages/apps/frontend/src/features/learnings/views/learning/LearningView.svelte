<script lang="ts">
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import ContextLink from "$components/common/context-link/ContextLink.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Button } from "$components/ui/button";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import {
		LearningActions,
		LearningForm,
		LearningReview,
	} from "$features/learnings/components/operational-learnings";
	import { WatchDetail } from "$features/services/components/watch-detail";
	import type { LearningSourceView } from "$features/learnings/lib/evidence";
	import type { OperationalLearning } from "$lib/api";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";

	import { initLearningViewController } from "./controller.svelte";

	const { id }: IdProp = $props();

	const ctrl = initLearningViewController(() => id);

	registerPageDescriptor(() => ({
		title: ctrl.kindLabel,
		contentHeading: ctrl.learning !== undefined,
	}));
</script>

{#snippet source(view: LearningSourceView)}
	{#if view.watchId}
		{@const watchId = view.watchId}
		<button
			type="button"
			class="self-start text-left font-medium hover:underline"
			aria-expanded={ctrl.openWatchId === watchId}
			onclick={() => ctrl.toggleWatch(watchId)}
		>
			{view.label}
		</button>
	{:else if view.href}
		<a class="self-start font-medium hover:underline" href={view.href}>{view.label}</a>
	{:else}
		<span class="font-medium">{view.label}</span>
	{/if}
{/snippet}

{#snippet headingFacts()}
	<ListRowFact>
		<span>{ctrl.originLabel}</span>
	</ListRowFact>
	<ListRowFact>
		<span>{ctrl.scopeLabel}</span>
	</ListRowFact>
	{#if ctrl.attributes}
		<ListRowFact>
			<span>Verified <Timestamp value={ctrl.attributes.lastVerifiedAt} style="short" /></span>
		</ListRowFact>
	{/if}
{/snippet}

{#snippet context()}
	{#if ctrl.attributes}
		{@const attributes = ctrl.attributes}
		<ContextGroup title="Details">
			<FactList>
				<Fact label="Origin" value={ctrl.originLabel} />
				<Fact label="Environment" value={ctrl.scopeLabel} />
				<Fact label="Recorded">
					<Timestamp value={attributes.createdAt} style="short" />
				</Fact>
				<Fact label="Verified">
					<Timestamp value={attributes.lastVerifiedAt} style="short" />
				</Fact>
				{#if attributes.confirmedAt}
					<Fact label="Confirmed">
						<Timestamp value={attributes.confirmedAt} style="short" />
					</Fact>
				{:else}
					<Fact label="Confirmed" fallback="Not yet" />
				{/if}
				<Fact label="Supporting observations" value={attributes.corroborationCount} />
				{#if attributes.playbook}
					<Fact label="Playbook" value={attributes.playbook.title} />
				{/if}
			</FactList>
		</ContextGroup>

		{#if ctrl.subjects.length}
			<ContextGroup title="Applies to">
				<ul class="flex flex-col">
					{#each ctrl.subjects as subject (subject.key)}
						<li>
							{#if subject.href}
								<ContextLink href={subject.href} title={subject.label} />
							{:else}
								<span class="block py-1.5 text-sm font-medium wrap-anywhere">
									{subject.label}
								</span>
							{/if}
						</li>
					{/each}
				</ul>
			</ContextGroup>
		{/if}
	{/if}
{/snippet}

{#snippet statement(learning: OperationalLearning)}
	{@const attributes = learning.attributes}
	<Panel as="section" aria-labelledby="learning-statement-title" class="flex flex-col gap-3">
		<h2 id="learning-statement-title" class="region-label">Learning</h2>
		{#if ctrl.editing}
			<LearningForm />
		{:else}
			<p class="type-lead max-w-[65ch] whitespace-pre-wrap wrap-anywhere">{attributes.body}</p>
			{#if attributes.applicabilityConditions}
				<p class="text-xs text-muted-foreground wrap-anywhere">
					Applies when {attributes.applicabilityConditions}
				</p>
			{/if}
			<LearningReview {learning} />
			{#if attributes.status === "retired"}
				<div class="flex flex-col gap-0.5 text-sm text-muted-foreground">
					{#if attributes.retiredAt}
						<p>Retired <Timestamp value={attributes.retiredAt} style="short" /></p>
					{/if}
					{#if attributes.retiredReason}
						<p class="wrap-anywhere">Reason: {attributes.retiredReason}</p>
					{/if}
				</div>
			{/if}
			{#if ctrl.replacementHref}
				<p class="text-sm">
					<a class="underline underline-offset-4" href={ctrl.replacementHref}>
						Open the learning that replaced it
					</a>
				</p>
			{/if}
			{#if ctrl.active}
				<LearningActions {learning} />
			{/if}
		{/if}
	</Panel>
{/snippet}

{#snippet contradictions()}
	<section aria-labelledby="learning-contradictions-title" class="flex flex-col gap-3">
		<SectionHeading
			id="learning-contradictions-title"
			title="Contradictions"
			count={ctrl.contradictionSources.length}
		/>
		<RowList label="Contradictions">
			{#each ctrl.contradictionSources as contradiction (contradiction.source.key)}
				<li class="flex flex-col gap-1 px-4 py-3 text-sm">
					<p class="wrap-anywhere">{contradiction.rationale}</p>
					{#if contradiction.proposedBody}
						<p class="text-muted-foreground wrap-anywhere">
							Proposed: {contradiction.proposedBody}
						</p>
					{/if}
					<p class="text-xs text-muted-foreground">
						Found <Timestamp value={contradiction.createdAt} style="short" /> from
						{@render source(contradiction.source)}, citing {contradiction.citedCount} records
					</p>
				</li>
			{/each}
		</RowList>
	</section>
{/snippet}

{#snippet evidence()}
	<section aria-labelledby="learning-evidence-title" class="flex flex-col gap-3">
		<SectionHeading
			id="learning-evidence-title"
			title="Supporting evidence"
			count={ctrl.evidence.length}
		/>
		<RowList label="Supporting evidence">
			{#each ctrl.evidence as item (item.key)}
				{@const watchId = item.watchId}
				{#if watchId}
					{@const open = ctrl.openWatchId === watchId}
					<li class="flex flex-col gap-3 px-4 py-3 text-sm">
						<div class="flex items-center justify-between gap-3">
							<span class="type-title">{item.label}</span>
							<Button
								variant="link"
								size="inline"
								aria-expanded={open}
								onclick={() => ctrl.toggleWatch(watchId)}
							>
								{open ? "Hide watch" : "Show watch"}
							</Button>
						</div>
						{#if open}
							<LoadingQueryWrapper query={ctrl.openWatchQuery}>
								{#snippet view(detail)}
									<div class="min-w-0 overflow-x-auto">
										<WatchDetail {detail} />
									</div>
								{/snippet}
							</LoadingQueryWrapper>
						{/if}
					</li>
				{:else if item.href}
					<ListRow title={item.label} href={item.href} />
				{:else}
					<ListRow title={item.label} />
				{/if}
			{/each}
		</RowList>
	</section>
{/snippet}

<PageCanvas context={ctrl.learning ? context : undefined} contextLabel="Learning context">
	<LoadingQueryWrapper query={ctrl.learningQuery}>
		{#snippet view(learning)}
			<PageHeading title={ctrl.kindLabel} status={ctrl.health} facts={headingFacts} />

			{#if ctrl.actionError}
				<InlineAlert bind:error={ctrl.actionError} />
			{/if}

			{@render statement(learning)}

			{#if ctrl.contradictionSources.length > 0}
				{@render contradictions()}
			{/if}

			{#if ctrl.evidence.length > 0}
				{@render evidence()}
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
</PageCanvas>
