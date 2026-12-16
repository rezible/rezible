<script lang="ts">
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import type { CheckedState } from "$features/situations/lib/brief";
	import ProviderReadCitation from "../investigation/ProviderReadCitation.svelte";

	type Props = { state: CheckedState };
	const { state }: Props = $props();
</script>

<section aria-labelledby="checked-title" class="flex flex-col gap-3">
	<SectionHeading id="checked-title" title="What Rezible checked" />

	{#if state.kind === "no_report"}
		<Panel>
			<EmptyState variant="line" message="No report has been published, so no reads are cited yet." />
		</Panel>
	{:else if state.kind === "none_cited"}
		<Panel>
			<EmptyState variant="line" message="The latest report cites no provider reads." />
		</Panel>
	{:else}
		<RowList label="Provider reads">
			{#each state.reads as checked (checked.id)}
				<li class="px-4 py-3">
					<ProviderReadCitation number={checked.number} read={checked.read} />
				</li>
			{/each}
		</RowList>
	{/if}
</section>
