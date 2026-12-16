<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";

	import { resolve } from "$app/paths";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import { Button } from "$components/ui/button";
	import { OperationalLearnings } from "$features/learnings/components/operational-learnings";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";

	import { initServiceViewController } from "./controller.svelte";
	import Health from "./health/Health.svelte";
	import WatchDefinition from "./watch-definition/WatchDefinition.svelte";
	import WatchForm from "./watch-form/WatchForm.svelte";

	const { id }: IdProp = $props();

	const ctrl = initServiceViewController(() => id);

	registerPageDescriptor(() => ({
		title: ctrl.serviceName,
		parents: [{ label: "System", path: resolve("/system/[[view=systemView]]", { view: "catalogue" }) }],
		contentHeading: ctrl.loaded,
	}));

	// Adding waits for the watch list, which carries the read estimate the form shows.
	const canAdd = $derived(ctrl.canEdit && ctrl.editingId === undefined && ctrl.readEstimate !== undefined);
	const missingInstallation = $derived(ctrl.metricInstallations.length === 0);
	const learningSubject = $derived({ kind: "entity" as const, id });
</script>

{#snippet headingFacts()}
	{#if ctrl.kind}
		<ListRowFact>
			<span>{ctrl.kind}</span>
		</ListRowFact>
	{/if}
	{#if ctrl.parentName}
		<ListRowFact>
			<span>Part of {ctrl.parentName}</span>
		</ListRowFact>
	{/if}
	{#if ctrl.lastObservedAt}
		<ListRowFact>
			<span>Observed <Timestamp value={ctrl.lastObservedAt} style="relative" /></span>
		</ListRowFact>
	{/if}
{/snippet}

{#snippet context()}
	<ContextGroup title="Details">
		<FactList>
			<Fact label="Kind" value={ctrl.kind} />
			{#if ctrl.parentName}
				<Fact label="Part of" value={ctrl.parentName} />
			{/if}
			{#if ctrl.lastObservedAt}
				<Fact label="Last observed">
					<Timestamp value={ctrl.lastObservedAt} style="short" />
				</Fact>
			{:else}
				<Fact label="Last observed" fallback="Not yet" />
			{/if}
			{#if ctrl.recordedAt}
				<Fact label="Recorded">
					<Timestamp value={ctrl.recordedAt} style="short" />
				</Fact>
			{/if}
		</FactList>
	</ContextGroup>

	<ContextGroup title="Sources">
		{#if ctrl.sources.length}
			<ul class="flex flex-col gap-2.5 text-sm">
				{#each ctrl.sources as source (source.id)}
					<li class="flex flex-col gap-0.5">
						<span class="font-medium wrap-anywhere">{source.integration}</span>
						<span class="text-xs text-muted-foreground wrap-anywhere">
							{#if source.name}
								{source.name}
							{/if}
							{#if source.name && source.lastObservedAt}
								·
							{/if}
							{#if source.lastObservedAt}
								Observed <Timestamp value={source.lastObservedAt} style="relative" />
							{/if}
						</span>
					</li>
				{/each}
			</ul>
		{:else}
			<p class="text-sm text-muted-foreground">No integration reports this service.</p>
		{/if}
	</ContextGroup>
{/snippet}

{#snippet addWatchAction()}
	{#if canAdd}
		<Button size="sm" variant="outline" disabled={missingInstallation} onclick={ctrl.openNew}>
			<RiAddLine data-icon="inline-start" />
			Add watch definition
		</Button>
	{/if}
{/snippet}

{#snippet watchDefinitions()}
	<LoadingQueryWrapper query={ctrl.definitionsQuery}>
		{#snippet view(definitions)}
			{#if definitions.length === 0 && !ctrl.isNew}
				<Panel>
					<EmptyState message="The service has no watch definitions." />
				</Panel>
			{:else}
				<Panel padding="none" class="flex flex-col divide-y px-4">
					{#if ctrl.isNew}
						<div class="py-4">
							<WatchForm />
						</div>
					{/if}
					{#each definitions as definition (definition.id)}
						{#if ctrl.editingId === definition.id}
							<div class="py-4">
								<WatchForm />
							</div>
						{:else}
							<WatchDefinition {definition} />
						{/if}
					{/each}
				</Panel>
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
{/snippet}

<PageCanvas {context} contextLabel="Service context">
	<PageHeading title={ctrl.serviceName} description={ctrl.description || undefined} facts={headingFacts} />

	<Health entityId={id} entityName={ctrl.serviceName} />

	<section aria-labelledby="watch-definitions-title" class="flex flex-col gap-3">
		<SectionHeading
			id="watch-definitions-title"
			title="Watch definitions"
			count={ctrl.definitions.length}
			actions={addWatchAction}
		/>
		{#if canAdd && missingInstallation}
			<p class="text-sm text-muted-foreground">
				Connect a metrics installation that reads watch metrics to add a watch definition.
			</p>
		{/if}
		{#if ctrl.verifyError}
			<InlineAlert bind:error={ctrl.verifyError} />
		{/if}
		{@render watchDefinitions()}
	</section>

	{#key id}
		<OperationalLearnings subject={learningSubject} layout="section" />
	{/key}
</PageCanvas>
