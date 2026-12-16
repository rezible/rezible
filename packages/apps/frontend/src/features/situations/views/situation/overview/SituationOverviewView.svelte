<script lang="ts">
	import { Button } from "$components/ui/button";
	import { Skeleton } from "$components/ui/skeleton";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import SituationSourceSheet from "$features/situations/components/situation-source-sheet/SituationSourceSheet.svelte";
	import { OperationalLearnings } from "$features/learnings/components/operational-learnings";
	import { initSituationOverviewController } from "./controller.svelte";
	import UnderstandingPanel from "./UnderstandingPanel.svelte";
	import NextChecksSection from "./NextChecksSection.svelte";
	import ObservationsSection from "./ObservationsSection.svelte";
	import ChangesSection from "./ChangesSection.svelte";
	import CheckedSection from "./CheckedSection.svelte";
	import UnseenSection from "./UnseenSection.svelte";
	import BriefContext from "./BriefContext.svelte";
	import SituationNotices from "./SituationNotices.svelte";
	import OutcomeSection from "./OutcomeSection.svelte";

	const controller = initSituationOverviewController();
	const attributes = $derived(controller.situationAttributes);
	const situationQuery = $derived(controller.situationQuery);
</script>

{#snippet context()}
	<BriefContext />
{/snippet}

{#snippet headingFacts()}
	{#if controller.reference}
		<ListRowFact>
			<span>{controller.reference}</span>
		</ListRowFact>
	{/if}
	{#each controller.headerFacts as fact (fact.key)}
		<ListRowFact>
			<span>
				{fact.label}
				<Timestamp value={fact.at} style="short" />
				{#if fact.detail}
					· {fact.detail}
				{/if}
			</span>
		</ListRowFact>
	{/each}
	{#if controller.longRunning}
		<ListRowFact>
			<span>{controller.longRunning.label}</span>
		</ListRowFact>
	{/if}
{/snippet}

{#if controller.situationUnavailable}
	<PageCanvas>
		<EmptyState
			variant="panel"
			message="Situation unavailable"
			detail="It may have been removed or you may not have access."
		/>
	</PageCanvas>
{:else if attributes}
	<PageCanvas {context} contextLabel="Situation context">
		<div class="flex flex-col gap-3">
			<PageHeading
				id="situation-title"
				title={attributes.title}
				status={controller.status}
				description={attributes.summary || undefined}
				facts={headingFacts}
			/>
			<SituationNotices notices={controller.notices} />
		</div>

		{#each controller.sections as section (section.kind)}
			{#if section.kind === "interpretation"}
				<UnderstandingPanel />
				{#if section.nextChecks.length > 0}
					<NextChecksSection nextChecks={section.nextChecks} />
				{/if}
			{:else if section.kind === "observations"}
				<ObservationsSection />
			{:else if section.kind === "changes"}
				<ChangesSection state={section.state} />
			{:else if section.kind === "checked"}
				<CheckedSection state={section.state} />
			{:else if section.kind === "unseen"}
				<UnseenSection state={section.state} />
			{/if}
		{/each}
		<OutcomeSection outcomes={controller.outcomes} />
		{#if controller.situationId}
			<!-- A learnings panel is created for one subject, so another situation gets its own. -->
			{#key controller.situationId}
				<OperationalLearnings
					subject={{ kind: "situation", id: controller.situationId }}
					layout="section"
				/>
			{/key}
		{/if}
	</PageCanvas>
{:else if situationQuery.isError}
	<PageCanvas>
		<div role="alert" class="flex flex-col items-start gap-3 text-sm">
			<p>The situation could not be loaded.</p>
			<Button variant="outline" size="sm" onclick={() => situationQuery.refetch()}>Retry</Button>
		</div>
	</PageCanvas>
{:else}
	<PageCanvas>
		<div class="flex flex-col gap-3" aria-label="Loading situation">
			<Skeleton class="h-9 w-2/3" />
			<Skeleton class="h-5 w-full" />
			<Skeleton class="h-5 w-4/5" />
		</div>
	</PageCanvas>
{/if}

<SituationSourceSheet target={controller.inspection.target} onClose={controller.inspection.close} />
