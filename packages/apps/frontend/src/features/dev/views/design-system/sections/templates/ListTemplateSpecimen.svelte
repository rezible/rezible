<script lang="ts">
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import { Badge } from "$components/ui/badge";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import FilteredListEmpty from "$components/layout/filtered-list-empty/FilteredListEmpty.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import FilterMultiSelect from "$components/forms/filter-multi-select/FilterMultiSelect.svelte";
	import FilterSelect from "$components/forms/filter-select/FilterSelect.svelte";
	import SearchInput from "$components/forms/search-input/SearchInput.svelte";
	import EventRow from "$features/events/components/event-row/EventRow.svelte";
	import {
		kindFilterOptions,
		statusFilterOptions,
		templateEntities,
		templateEventRow,
		templateFailedEventRow,
		templateNavRows,
		templateNow,
		type TemplateRowStatus,
	} from "./fixtures";

	let search = $state("");
	let statusFilter = $state<"" | TemplateRowStatus>("");
	let kindFilter = $state<string[]>([]);

	const activeFilters = $derived(
		(search.trim() !== "" ? 1 : 0) + (statusFilter !== "" ? 1 : 0) + (kindFilter.length > 0 ? 1 : 0)
	);

	const clearFilters = () => {
		search = "";
		statusFilter = "";
		kindFilter = [];
	};

	const filteredRows = $derived.by(() => {
		const query = search.trim().toLowerCase();
		return templateNavRows.filter((row) => {
			if (statusFilter && row.statusKey !== statusFilter) {
				return false;
			}
			if (kindFilter.length > 0 && !kindFilter.includes(row.kindKey)) {
				return false;
			}
			if (query) {
				const haystack = `${row.reference} ${row.title}`.toLowerCase();
				if (!haystack.includes(query)) {
					return false;
				}
			}
			return true;
		});
	});

	const filterBinding = $derived({
		committedActive: activeFilters > 0,
		clear: clearFilters,
	});
</script>

<div id="template-list" class="flex flex-col gap-8">
	<section aria-labelledby="template-nav-heading" class="flex flex-col gap-3">
		<SectionHeading id="template-nav-heading" level={3} title="Navigational list" />
		<FilterPage {activeFilters} onclear={clearFilters} padded={false}>
			{#snippet filters()}
				<SearchInput
					id="template-list-search"
					placeholder="Search records…"
					value={search}
					oninput={(value) => {
						search = value;
					}}
				/>
				<FilterSelect
					id="template-list-status"
					label="Status"
					options={statusFilterOptions}
					value={statusFilter}
					onchange={(value) => {
						statusFilter = value;
					}}
				/>
				<FilterMultiSelect
					id="template-list-kind"
					label="Kind"
					noun="kinds"
					options={kindFilterOptions}
					value={kindFilter}
					onchange={(value) => {
						kindFilter = value;
					}}
				/>
			{/snippet}

			{#if filteredRows.length === 0}
				<FilteredListEmpty filters={filterBinding} noun="records">
					<EmptyState variant="panel" message="No records yet." />
				</FilteredListEmpty>
			{:else}
				<RowList label="Template navigational records">
					{#each filteredRows as row (row.id)}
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
							href={`#template-list-${row.id}`}
							status={row.status}
							reference={row.reference}
							{facts}
						/>
					{/each}
				</RowList>
				<p class="text-xs text-muted-foreground tabular-nums">
					1–{filteredRows.length} of {filteredRows.length}
				</p>
			{/if}
		</FilterPage>
	</section>

	<section aria-labelledby="template-events-heading" class="flex flex-col gap-3">
		<SectionHeading id="template-events-heading" level={3} title="Expandable event rows" />
		<RowList label="Template event rows">
			<EventRow row={templateEventRow}>
				{#snippet details()}
					<dl class="grid grid-cols-1 gap-x-4 gap-y-2 text-xs sm:grid-cols-[7rem_minmax(0,1fr)]">
						<dt class="text-muted-foreground">Cluster</dt>
						<dd class="font-mono">prod-eu-west-1</dd>
						<dt class="text-muted-foreground">Revision</dt>
						<dd class="font-mono select-all">9f4c2b8a1d7e0c3a</dd>
						<dt class="text-muted-foreground">Change</dt>
						<dd class="text-foreground">Redis maxPoolSize changed from 64 to 16.</dd>
					</dl>
				{/snippet}
			</EventRow>
			<EventRow row={templateFailedEventRow} defaultExpanded>
				{#snippet details()}
					<p class="text-xs text-muted-foreground">
						Projection failed: unknown label key <code>topology.kubernetes.io/region</code>
						.
					</p>
				{/snippet}
			</EventRow>
		</RowList>
	</section>

	<section aria-labelledby="template-entities-heading" class="flex flex-col gap-3">
		<SectionHeading id="template-entities-heading" level={3} title="Catalogue entity rows" />
		<RowList label="Template catalogue entities">
			{#each templateEntities as entity (entity.id)}
				<li
					class="relative flex min-h-[60px] items-center gap-3 px-4 py-3 transition-colors duration-150 has-[a[data-row-link]:hover]:bg-muted/50 has-[a[data-row-link]:focus-visible]:outline-2 has-[a[data-row-link]:focus-visible]:-outline-offset-2 has-[a[data-row-link]:focus-visible]:outline-ring"
				>
					<div class="flex min-w-0 flex-1 flex-col gap-1">
						<div class="flex flex-wrap items-center gap-2">
							<a
								data-row-link
								href={`#template-entity-${entity.id}`}
								onclick={(event) => event.preventDefault()}
								class="type-title outline-none after:absolute after:inset-0"
							>
								{entity.displayName}
							</a>
							<Badge variant="neutral">{entity.kind}</Badge>
							{#if entity.possibleMatch}
								<Badge variant="warning">Possible match</Badge>
							{/if}
						</div>
						<p class="text-xs text-muted-foreground">
							{entity.sources.join(", ")} · Last seen
							<Timestamp value={entity.lastSeenAt} style="relative" now={templateNow} />
						</p>
					</div>
					<RiArrowRightSLine class="size-4 shrink-0 text-muted-foreground/60" aria-hidden="true" />
				</li>
			{/each}
		</RowList>
	</section>
</div>
