<script lang="ts">
	import { resolve } from "$app/paths";
	import type { AlertDefinition } from "$lib/api";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import { attentionStatus } from "$features/signals/lib/attention";

	type Props = {
		definition: AlertDefinition;
	};

	const { definition }: Props = $props();

	const attrs = $derived(definition.attributes);
	const attention = $derived(attentionStatus(attrs.attention));
	const groupLabels = $derived(attrs.identityGroupLabels.join(", "));
</script>

{#snippet facts()}
	<ListRowFact>
		<span>Grouped by {groupLabels}</span>
	</ListRowFact>
{/snippet}

<ListRow
	title={attrs.title}
	href={resolve("/signals/[id]/[[view=signalView]]", { id: definition.id })}
	summary={attrs.description}
	status={attention}
	facts={groupLabels ? facts : undefined}
/>
