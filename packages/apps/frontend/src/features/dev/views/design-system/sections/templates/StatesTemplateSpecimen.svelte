<script lang="ts">
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";
	import RiInboxLine from "remixicon-svelte/icons/inbox-line";
	import RiRefreshLine from "remixicon-svelte/icons/refresh-line";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import StatePanel from "$components/common/state-panel/StatePanel.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import EventRow from "$features/events/components/event-row/EventRow.svelte";
	import { templateEntities, templateEventRow, templateNavRows, templateNow } from "./fixtures";

	let retryCount = $state(0);

	const forcedFilteredEmpty = {
		committedActive: true,
		clear: () => {},
	};

	const narrowEntity = templateEntities[0];
</script>

<div id="template-states" class="flex flex-col gap-8">
	<div class="grid gap-6 lg:grid-cols-2">
		<section aria-labelledby="states-unfiltered-heading" class="flex flex-col gap-3">
			<SectionHeading id="states-unfiltered-heading" level={3} title="Unfiltered empty state" />
			<EmptyState
				variant="panel"
				icon={RiInboxLine}
				message="No situations yet."
				detail="Situations open from connected alert sources, or when someone reports one."
				class="flex-1"
			>
				{#snippet actions()}
					<Button
						variant="default"
						size="sm"
						href="#template-integrations"
						onclick={(event) => event.preventDefault()}
					>
						Connect integrations
					</Button>
				{/snippet}
			</EmptyState>
		</section>

		<section aria-labelledby="states-filtered-heading" class="flex flex-col gap-3">
			<SectionHeading id="states-filtered-heading" level={3} title="Filtered empty state" />
			<FilteredListEmpty filters={forcedFilteredEmpty} noun="situations" class="flex-1">
				<EmptyState variant="panel" message="No situations yet." class="flex-1" />
			</FilteredListEmpty>
		</section>
	</div>

	<div class="grid gap-6 lg:grid-cols-2">
		<section aria-labelledby="states-error-heading" class="flex flex-col gap-3">
			<SectionHeading id="states-error-heading" level={3} title="Error state" />
			<StatePanel
				tone="danger"
				icon={RiErrorWarningLine}
				title="Could not load records."
				detail="The API did not respond. Try refreshing the list."
				class="flex-1"
			>
				{#snippet actions()}
					<Button
						variant="outline"
						size="sm"
						onclick={() => {
							retryCount += 1;
						}}
					>
						<RiRefreshLine aria-hidden="true" />
						Retry
					</Button>
				{/snippet}
			</StatePanel>
			{#if retryCount > 0}
				<p role="status" class="text-xs text-muted-foreground">
					Retry requested ({retryCount}).
				</p>
			{/if}
		</section>

		<section aria-labelledby="states-loading-heading" class="flex flex-col gap-3">
			<SectionHeading id="states-loading-heading" level={3} title="Loading state" />
			<ListSkeleton label="Loading template records" rows={3} class="flex-1" />
		</section>
	</div>

	<section aria-labelledby="states-inline-heading" class="flex flex-col gap-3">
		<SectionHeading id="states-inline-heading" level={3} title="Inline empty state" />
		<Panel>
			<EmptyState variant="line" message="No review notes yet.">
				{#snippet actions()}
					<Button
						variant="outline"
						size="sm"
						href="#template-add-note"
						onclick={(event) => event.preventDefault()}
					>
						Add note
					</Button>
				{/snippet}
			</EmptyState>
		</Panel>
	</section>

	<section aria-labelledby="states-narrow-heading" class="flex flex-col gap-3">
		<SectionHeading id="states-narrow-heading" level={3} title="Narrow containers (360px)" />
		<div class="flex flex-wrap items-start gap-6">
			<div class="w-full max-w-[360px]">
				<RowList label="Narrow navigational rows">
					{#each templateNavRows.slice(0, 2) as row (row.id)}
						{#snippet facts()}
							<ListRowFact>
								<span>
									Updated <Timestamp
										value={row.updatedAt}
										style="relative"
										now={templateNow}
									/>
								</span>
							</ListRowFact>
						{/snippet}
						<ListRow
							title={row.title}
							href={`#narrow-${row.id}`}
							status={row.status}
							reference={row.reference}
							{facts}
						/>
					{/each}
				</RowList>
			</div>

			<div class="w-full max-w-[360px]">
				<RowList label="Narrow event row">
					<EventRow row={templateEventRow}>
						{#snippet details()}
							<p class="text-xs text-muted-foreground">
								Redis maxPoolSize changed from 64 to 16.
							</p>
						{/snippet}
					</EventRow>
				</RowList>
			</div>

			<div class="w-full max-w-[360px]">
				<RowList label="Narrow catalogue entity row">
					<li
						class="relative flex min-h-[60px] items-center gap-3 px-4 py-3 transition-colors duration-150 has-[a[data-row-link]:hover]:bg-muted/50 has-[a[data-row-link]:focus-visible]:outline-2 has-[a[data-row-link]:focus-visible]:-outline-offset-2 has-[a[data-row-link]:focus-visible]:outline-ring"
					>
						<div class="flex min-w-0 flex-1 flex-col gap-1">
							<div class="flex flex-wrap items-center gap-2">
								<a
									data-row-link
									href={`#narrow-entity-${narrowEntity.id}`}
									onclick={(event) => event.preventDefault()}
									class="type-title outline-none after:absolute after:inset-0"
								>
									{narrowEntity.displayName}
								</a>
								<Badge variant="neutral">{narrowEntity.kind}</Badge>
							</div>
							<p class="text-xs text-muted-foreground">
								{narrowEntity.sources.join(", ")} · Last seen
								<Timestamp
									value={narrowEntity.lastSeenAt}
									style="relative"
									now={templateNow}
								/>
							</p>
						</div>
						<RiArrowRightSLine
							class="size-4 shrink-0 text-muted-foreground/60"
							aria-hidden="true"
						/>
					</li>
				</RowList>
			</div>
		</div>
	</section>
</div>
