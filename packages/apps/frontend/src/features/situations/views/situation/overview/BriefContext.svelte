<script lang="ts">
	import { resolve } from "$app/paths";
	import { Skeleton } from "$components/ui/skeleton";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import ContextLink from "$components/common/context-link/ContextLink.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timeline from "$components/common/timeline/Timeline.svelte";
	import { incidentResponseStatus, incidentSeverityStatus } from "$features/incidents/lib/status";
	import { entityHref } from "$features/system/lib/routes";
	import BriefServiceName from "./BriefServiceName.svelte";
	import { useSituationOverviewController } from "./controller.svelte";
	import WhyPanel from "./WhyPanel.svelte";

	const controller = useSituationOverviewController();
</script>

<ContextGroup id="brief-scope-title" title="Scope">
	<FactList>
		<Fact label="Environment" value={controller.environment} fallback="Unknown" />
		{#if controller.services.length}
			<Fact label="Services">
				<div class="flex flex-col items-end gap-1">
					{#each controller.services as service (service.id)}
						<BriefServiceName {service} href={entityHref(service.id)} />
					{/each}
				</div>
			</Fact>
		{:else}
			<Fact label="Services" fallback="None identified" />
		{/if}
	</FactList>
</ContextGroup>

<WhyPanel />

<ContextGroup id="linked-incidents-title" title="Linked incidents">
	{#if controller.situation.linkedIncidents.length}
		<ul class="flex flex-col gap-1">
			{#each controller.situation.linkedIncidents as incident (incident.id)}
				{#snippet meta()}
					<StatusBadge
						status={incidentResponseStatus(incident.attributes.responseState)}
						variant="inline"
					/>
					<StatusBadge
						status={incidentSeverityStatus(incident.attributes.severity)}
						variant="inline"
					/>
					{#if incident.id === controller.situation.declaredIncidentId}
						<span>Created for this incident</span>
					{/if}
				{/snippet}
				<li>
					<ContextLink
						href={resolve("/incidents/[ref]/[[view=incidentView]]", {
							ref: incident.attributes.reference,
						})}
						reference={incident.attributes.reference}
						title={incident.attributes.title}
						{meta}
					/>
				</li>
			{/each}
		</ul>
	{:else if controller.situation.linkedIncidentsLoading}
		<Skeleton class="h-4 w-2/3" />
	{:else}
		<p class="text-sm text-muted-foreground">Not linked to an incident.</p>
	{/if}
</ContextGroup>

<ContextGroup id="brief-timeline-title" title="Timeline">
	{#if controller.timeline.length}
		<Timeline entries={controller.timeline} label="Situation timeline" timestampStyle="short" />
	{:else}
		<p class="text-sm text-muted-foreground">No timeline events.</p>
	{/if}
</ContextGroup>
