<script lang="ts">
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import { initIncidentOverviewController } from "./controller.svelte";
	import IncidentOverviewContext from "./IncidentOverviewContext.svelte";
	import IncidentChanges from "./incident-changes/IncidentChanges.svelte";
	import ResponseHistory from "./response-history/ResponseHistory.svelte";

	const overview = initIncidentOverviewController();
</script>

{#snippet context()}
	<IncidentOverviewContext />
{/snippet}

{#if overview.attributes}
	<PageCanvas {context} contextLabel="Incident context">
		<div class="flex flex-col gap-4">
			<PageHeading title={overview.title} />
			{#if overview.summary}
				<Panel class="flex flex-col gap-3">
					<p class="type-lead max-w-[72ch] whitespace-pre-wrap wrap-anywhere">{overview.summary}</p>
					<div
						class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 text-xs text-muted-foreground wrap-anywhere empty:hidden"
					>
						{#if overview.provider}
							<span>
								Imported from <span class="capitalize">{overview.provider}</span>
							</span>
						{:else if overview.declaredBy}
							<span>Declared by {overview.declaredBy}</span>
						{/if}
						{#if overview.updatedAt}
							<span>
								Incident updated <Timestamp value={overview.updatedAt} style="short" />
							</span>
						{/if}
					</div>
				</Panel>
			{/if}
		</div>

		<section aria-labelledby="affected-services-title" class="flex flex-col gap-3">
			<SectionHeading
				id="affected-services-title"
				title="Affected services"
				count={overview.services.length || undefined}
			/>
			{#if overview.services.length}
				<RowList label="Affected services">
					{#each overview.services as service (service.key)}
						{#snippet facts()}
							{#if service.source}
								<ListRowFact>
									<span>From {service.source}</span>
								</ListRowFact>
							{/if}
						{/snippet}
						<ListRow title={service.name} summary={service.note} {facts} />
					{/each}
				</RowList>
			{:else}
				<Panel>
					<EmptyState variant="line" message="No affected services recorded." />
				</Panel>
			{/if}
		</section>

		<ResponseHistory />

		<IncidentChanges />
	</PageCanvas>
{/if}
