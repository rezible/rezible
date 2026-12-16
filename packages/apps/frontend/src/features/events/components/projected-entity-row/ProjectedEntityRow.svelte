<script lang="ts">
	import { createQuery } from "@tanstack/svelte-query";
	import { resolve } from "$app/paths";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import { getAlertOptions, getIncidentOptions, type EventProjectionEntity } from "$lib/api";
	import { incidentResponseStatus } from "$features/incidents/lib/status";
	import { eventKindLabel } from "$features/events/lib/presentation";

	type Props = {
		entity: EventProjectionEntity;
	};
	const { entity }: Props = $props();

	const entityKind = $derived(entity.entityKind.toLowerCase());

	const alertQuery = createQuery(() => ({
		...getAlertOptions({ path: { id: entity.entityId } }),
		enabled: entityKind === "alert",
	}));
	const incidentQuery = createQuery(() => ({
		...getIncidentOptions({ path: { id: entity.entityId } }),
		enabled: entityKind === "incident",
	}));

	const alert = $derived(alertQuery.data?.data);
	const incident = $derived(incidentQuery.data?.data);
</script>

{#if alert}
	<ListRow
		title={alert.attributes.title}
		href={resolve("/signals/[id]/[[view=signalView]]", { id: alert.id })}
		summary={alert.attributes.description || undefined}
	/>
{:else if incident}
	<ListRow
		title={incident.attributes.title}
		reference={incident.attributes.reference}
		href={resolve("/incidents/[ref]/[[view=incidentView]]", { ref: incident.attributes.reference })}
		status={incidentResponseStatus(incident.attributes.responseState)}
	/>
{:else}
	<ListRow title={eventKindLabel(entity.entityKind)} summary={entity.entityId} />
{/if}
