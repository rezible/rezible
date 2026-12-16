<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import RiCloseLine from "remixicon-svelte/icons/close-line";
	import { formatProseTimes } from "$lib/time";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import * as Popover from "$components/ui/popover";
	import { Skeleton } from "$components/ui/skeleton";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import PageHeading from "$components/layout/page-heading/PageHeading.svelte";
	import SituationCombobox from "$features/situations/components/situation-combobox/SituationCombobox.svelte";
	import { useIncidentResponse } from "../response.svelte";
	import { initIncidentOverviewController, type LinkedSituationView } from "./controller.svelte";
	import IncidentOverviewContext from "./IncidentOverviewContext.svelte";
	import ResolutionBrief from "./ResolutionBrief.svelte";

	const overview = initIncidentOverviewController();
	const response = useIncidentResponse();
</script>

{#snippet context()}
	<IncidentOverviewContext />
{/snippet}

{#snippet headingFacts()}
	{#if overview.reference}
		<ListRowFact>
			<span>{overview.reference}</span>
		</ListRowFact>
	{/if}
	{#if overview.openedAt}
		<ListRowFact>
			<span>Opened <Timestamp value={overview.openedAt} style="short" /></span>
		</ListRowFact>
	{/if}
	{#if overview.resolvedAt}
		<ListRowFact>
			<span>Resolved <Timestamp value={overview.resolvedAt} style="short" /></span>
		</ListRowFact>
	{/if}
	{#if overview.declaredBy}
		<ListRowFact>
			<span>Declared by {overview.declaredBy}</span>
		</ListRowFact>
	{/if}
{/snippet}

{#snippet linkSituationAction()}
	<SituationCombobox linkedIds={response.linkedSituationIds} onSelect={response.linkSituation}>
		{#snippet trigger(props)}
			<Button {...props} variant="outline" size="sm">
				<RiAddLine />
				Link situation
			</Button>
		{/snippet}
	</SituationCombobox>
{/snippet}

{#snippet unlinkSituation(situation: LinkedSituationView)}
	<Popover.Root>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button {...props} variant="ghost" size="icon-sm" aria-label="Unlink {situation.title}">
					<RiCloseLine />
				</Button>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content class="flex w-64 flex-col gap-3" align="end">
			<p class="text-sm">Unlink this situation? It will be re-evaluated and may close.</p>
			<Button
				size="sm"
				variant="outline"
				class="self-end"
				onclick={() => response.unlinkSituation(situation.id)}
			>
				Unlink
			</Button>
		</Popover.Content>
	</Popover.Root>
{/snippet}

{#snippet currentUnderstanding(situation: LinkedSituationView)}
	<Panel
		as="section"
		aria-labelledby="current-understanding-title"
		class="group relative flex items-center gap-4 transition-colors duration-150 has-[a:hover]:bg-muted/50 has-[a:focus-visible]:outline-2 has-[a:focus-visible]:outline-offset-2 has-[a:focus-visible]:outline-ring"
	>
		<div class="flex min-w-0 flex-1 flex-col gap-2">
			<h2 id="current-understanding-title" class="region-label">Current understanding</h2>
			<a
				href={situation.reportHref}
				class="type-lead max-w-[65ch] text-foreground outline-none after:absolute after:inset-0"
			>
				{formatProseTimes(situation.conclusion ?? "")}
			</a>
			<p class="text-xs text-muted-foreground">From {situation.title}</p>
		</div>
		<RiArrowRightSLine
			class="size-4 shrink-0 text-muted-foreground/60 transition-colors group-hover:text-foreground"
			aria-hidden="true"
		/>
	</Panel>
{/snippet}

{#if overview.attributes}
	<PageCanvas {context} contextLabel="Incident context">
		<PageHeading
			title={overview.title}
			status={overview.status}
			description={overview.summary || undefined}
			facts={headingFacts}
		/>

		{#if overview.currentUnderstanding}
			{@render currentUnderstanding(overview.currentUnderstanding)}
		{/if}

		<section aria-labelledby="linked-situations-title" class="flex flex-col gap-3">
			<SectionHeading
				id="linked-situations-title"
				title="Linked situations"
				count={overview.situationLinks.length}
				actions={linkSituationAction}
			/>
			{#if overview.situationLinks.length}
				<RowList label="Linked situations">
					{#each overview.situationLinks as situation (situation.id)}
						{#snippet facts()}
							{#if situation.closedAt}
								<ListRowFact>
									<span>Closed <Timestamp value={situation.closedAt} style="short" /></span>
								</ListRowFact>
							{/if}
						{/snippet}
						{#snippet aside()}
							<div class="flex items-center gap-2">
								{#if situation.createdForIncident}
									<Badge variant="neutral">Created for this incident</Badge>
								{/if}
								{@render unlinkSituation(situation)}
							</div>
						{/snippet}
						<ListRow
							title={situation.title}
							href={situation.href}
							status={situation.status}
							{facts}
							{aside}
						/>
					{/each}
				</RowList>
			{:else}
				<Panel>
					<EmptyState variant="line" message="No situations are linked to this incident." />
				</Panel>
			{/if}
		</section>

		<section aria-labelledby="affected-services-title" class="flex flex-col gap-3">
			<SectionHeading
				id="affected-services-title"
				title="Affected services"
				count={overview.services.length}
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

		<ResolutionBrief />
	</PageCanvas>
{:else}
	<PageCanvas>
		<div class="flex flex-col gap-3" aria-label="Loading incident">
			<Skeleton class="h-9 w-2/3" />
			<Skeleton class="h-5 w-full" />
			<Skeleton class="h-5 w-4/5" />
		</div>
	</PageCanvas>
{/if}
