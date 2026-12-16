<script lang="ts">
	import RowList from "$components/common/row-list/RowList.svelte";
	import { resolve } from "$app/paths";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import FilterPage from "$components/layout/filter-page/FilterPage.svelte";
	import ListSkeleton from "$components/layout/list-skeleton/ListSkeleton.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import { shiftStatus } from "$features/oncall/lib/shift-status";
	import { initOncallShiftsListController } from "./controller.svelte";

	registerPageDescriptor(() => ({ title: "Oncall Shifts" }));

	const controller = initOncallShiftsListController();
</script>

<FilterPage>
	<PaginatedQueryListBox {...controller.paginatedShiftsQuery}>
		<LoadingQueryWrapper
			query={controller.query}
			feedback="quiet"
			isEmpty={(shifts) => shifts.length === 0}
		>
			{#snippet loading()}
				<ListSkeleton label="Loading shifts" />
			{/snippet}
			{#snippet empty()}
				<p class="rounded-lg border bg-card p-6 text-sm text-muted-foreground">No shifts found.</p>
			{/snippet}
			{#snippet view(shifts)}
				<RowList>
					{#each shifts as shift (shift.id)}
						{#snippet window()}
							<ListRowFact>
								<Timestamp value={shift.attributes.startAt} />
								<span aria-hidden="true">–</span>
								<Timestamp value={shift.attributes.endAt} />
							</ListRowFact>
						{/snippet}
						<ListRow
							title={shift.attributes.roster.attributes.name}
							href={resolve("/(hidden)/oncall/shifts/[id]", { id: shift.id })}
							summary={shift.attributes.user.attributes.name}
							status={shiftStatus(shift, controller.now)}
							facts={window}
						/>
					{/each}
				</RowList>
			{/snippet}
		</LoadingQueryWrapper>
	</PaginatedQueryListBox>
</FilterPage>
