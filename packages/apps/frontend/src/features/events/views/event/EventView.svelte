<script lang="ts">
	import { resolve } from "$app/paths";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import ProjectedEntityRow from "$features/events/components/projected-entity-row/ProjectedEntityRow.svelte";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { initEventViewController } from "./controller.svelte";

	const { id }: IdProp = $props();

	const ctrl = initEventViewController(() => id);

	registerPageDescriptor(() => ({
		title: ctrl.eventTitle || "Event",
		parents: [{ label: "Events", path: resolve("/events") }],
		contentHeading: ctrl.event !== undefined,
	}));
</script>

{#snippet headingFacts()}
	{#if ctrl.presentation}
		<ListRowFact>
			<span>{ctrl.presentation.kindLabel}</span>
		</ListRowFact>
		<ListRowFact>
			<span>Occurred <Timestamp value={ctrl.presentation.occurredAt} style="short" /></span>
		</ListRowFact>
		{#if ctrl.presentation.identifier}
			<ListRowFact>
				<span class="wrap-anywhere">{ctrl.presentation.identifier}</span>
			</ListRowFact>
		{/if}
	{/if}
{/snippet}

{#snippet context()}
	{#if ctrl.attributes}
		{@const attributes = ctrl.attributes}
		<ContextGroup title="Details">
			<FactList>
				<Fact label="Kind" value={ctrl.presentation?.kindLabel} />
				<Fact label="Occurred">
					<Timestamp value={attributes.occurredAt} style="short" />
				</Fact>
				<Fact label="Received">
					<Timestamp value={attributes.receivedAt} style="short" />
				</Fact>
				{#if ctrl.projection}
					<Fact label="Projected">
						<Timestamp value={ctrl.projection.completedAt} style="short" />
					</Fact>
				{/if}
			</FactList>
		</ContextGroup>

		<ContextGroup title="Source">
			<FactList>
				<Fact label="Provider" value={attributes.resourceRef.provider} />
				<Fact label="Namespace" value={attributes.resourceRef.providerNamespace} />
				<Fact label="Event source" value={attributes.providerEventSource} />
				<Fact label="Event ID" layout="stacked">
					<span class="font-mono text-xs break-all select-all">{ctrl.event?.id}</span>
				</Fact>
			</FactList>
		</ContextGroup>
	{/if}
{/snippet}

{#snippet failure()}
	{#if ctrl.attributes?.failure}
		{@const failure = ctrl.attributes.failure}
		<Panel as="section" aria-labelledby="event-failure-title" class="flex flex-col gap-2">
			<h2 id="event-failure-title" class="region-label">Processing failed</h2>
			<p class="type-lead wrap-anywhere">{failure.reason}</p>
			<p class="text-xs text-muted-foreground">
				Failed <Timestamp value={failure.failedAt} style="short" />
			</p>
		</Panel>
	{/if}
{/snippet}

{#snippet projectedEntities()}
	{@const entities = ctrl.projection?.entities ?? []}
	<section aria-labelledby="event-projection-title" class="flex flex-col gap-3">
		<SectionHeading id="event-projection-title" title="Projected records" count={entities.length} />
		{#if entities.length}
			<RowList label="Projected records">
				{#each entities as entity (`${entity.entityKind}-${entity.entityId}`)}
					<ProjectedEntityRow {entity} />
				{/each}
			</RowList>
		{:else}
			<Panel>
				{#if ctrl.projection}
					<EmptyState message="The event did not change any record." />
				{:else}
					<EmptyState message="The event has not been projected yet." />
				{/if}
			</Panel>
		{/if}
	</section>
{/snippet}

{#snippet recordedAttributes()}
	<section aria-labelledby="event-attributes-title" class="flex flex-col gap-3">
		<SectionHeading
			id="event-attributes-title"
			title="Attributes"
			count={ctrl.recordedAttributes.length}
		/>
		{#if ctrl.recordedAttributes.length}
			<Panel as="dl" padding="none" class="divide-y">
				{#each ctrl.recordedAttributes as entry (entry.key)}
					<div
						class="grid gap-1 px-4 py-2.5 text-sm sm:grid-cols-[minmax(0,12rem)_minmax(0,1fr)] sm:gap-4"
					>
						<dt class="text-muted-foreground wrap-anywhere">{entry.key}</dt>
						<dd class="font-mono text-xs leading-5 whitespace-pre-wrap wrap-anywhere">
							{entry.value}
						</dd>
					</div>
				{/each}
			</Panel>
		{:else}
			<Panel>
				<EmptyState message="The event recorded no attributes." />
			</Panel>
		{/if}
	</section>
{/snippet}

<PageCanvas context={ctrl.event ? context : undefined} contextLabel="Event details">
	<LoadingQueryWrapper query={ctrl.eventQuery}>
		{#snippet view()}
			<PageHeading title={ctrl.eventTitle} status={ctrl.status} facts={headingFacts} />
			{@render failure()}
			{@render projectedEntities()}
			{@render recordedAttributes()}
		{/snippet}
	</LoadingQueryWrapper>
</PageCanvas>
