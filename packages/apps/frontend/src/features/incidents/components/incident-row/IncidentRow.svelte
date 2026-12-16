<script lang="ts">
	import { resolve } from "$app/paths";
	import type { Incident } from "$lib/api";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { incidentListRow } from "$features/incidents/lib/row";

	type Props = {
		incident: Incident;
	};

	let { incident }: Props = $props();

	const row = $derived(incidentListRow(incident));
	const href = $derived(resolve("/incidents/[ref]/[[view=incidentView]]", { ref: row.reference }));
</script>

{#snippet facts()}
	<ListRowFact>
		<span>Opened <Timestamp value={row.openedAt} style="compact" /></span>
	</ListRowFact>
	{#if row.services.length}
		<ListRowFact>
			<span>
				{row.services.join(", ")}{#if row.moreServices > 0}&nbsp;+{row.moreServices}{/if}
			</span>
		</ListRowFact>
	{/if}
{/snippet}

<!-- Severity leads the row in a fixed column, so titles align whether or not an incident has one. -->
{#snippet severity()}
	<div class="w-20">
		{#if row.severity}
			<StatusBadge status={row.severity} class="h-6 px-2.5 text-sm [&>svg]:size-3.5!" />
		{:else}
			<span class="text-sm text-muted-foreground">
				<span aria-hidden="true">—</span>
				<span class="sr-only">No severity</span>
			</span>
		{/if}
	</div>
{/snippet}

<ListRow
	title={row.title}
	{href}
	summary={row.summary}
	status={row.response}
	reference={row.reference}
	lead={severity}
	{facts}
/>
