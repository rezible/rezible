<script lang="ts">
	import ProseText from "$components/common/prose-text/ProseText.svelte";
	import { resolve } from "$app/paths";
	import type { SituationSummary } from "$lib/api";
	import { Skeleton } from "$components/ui/skeleton";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import type { SituationConclusion } from "$features/situations/lib/model";
	import { situationHref } from "$features/situations/lib/routes";
	import { longRunningStatus, situationStatus, situationRowTime } from "$features/situations/lib/status";
	import { timeDisplay } from "$lib/time-display.svelte";

	type Props = {
		situation: SituationSummary;
		/** Render time, used only to decide the long-running marker; the display clock when omitted. */
		now?: number;
		/** Latest investigation conclusion; shown in place of the summary when published. */
		conclusion?: SituationConclusion;
	};

	let { situation, now, conclusion }: Props = $props();

	const attributes = $derived(situation.attributes);
	const status = $derived(situationStatus(attributes));
	const renderTime = $derived(now ?? timeDisplay.now);
	const longRunning = $derived(longRunningStatus(attributes, renderTime));
	const observationCount = $derived(attributes.observationCount);
	const linkedIncidents = $derived(
		attributes.linkedIncidents.map((incident) => ({
			id: incident.id,
			href: resolve("/incidents/[ref]/[[view=incidentView]]", { ref: incident.reference }),
			label: incident.resolved ? `${incident.reference} (resolved)` : incident.reference,
		}))
	);
	const time = $derived(situationRowTime(attributes));
	const summary = $derived(attributes.summary.trim());
</script>

{#snippet body()}
	{#if conclusion?.kind === "loading"}
		<Skeleton class="h-5 w-3/4" />
	{:else if conclusion?.kind === "text"}
		<p class="line-clamp-1 text-sm">
			<span class="text-muted-foreground">Latest conclusion ·</span>
			<ProseText text={conclusion.text} />
		</p>
	{:else if summary}
		<p class="line-clamp-1 text-sm text-muted-foreground wrap-anywhere">{summary}</p>
	{/if}
{/snippet}

{#snippet facts()}
	<ListRowFact>
		<span>{time.label}</span>
		<Timestamp value={time.at} style="compact" />
	</ListRowFact>
	{#if time.reason}
		<ListRowFact>
			<span>{time.reason}</span>
		</ListRowFact>
	{/if}
	<ListRowFact>
		<span>{attributes.environment.displayName}</span>
	</ListRowFact>
	<ListRowFact>
		<span class="tabular-nums">
			{observationCount}
			{observationCount === 1 ? "observation" : "observations"}
		</span>
	</ListRowFact>
	{#if attributes.declaredIncidentId}
		<ListRowFact>
			<span>Created for an incident</span>
		</ListRowFact>
	{/if}
	{#each linkedIncidents as incident (incident.id)}
		<ListRowFact>
			<a class="relative z-10 underline-offset-4 hover:underline" href={incident.href}>
				{incident.label}
			</a>
		</ListRowFact>
	{/each}
{/snippet}

{#snippet aside()}
	{#if longRunning}
		<StatusBadge status={longRunning} variant="inline" />
	{/if}
{/snippet}

<ListRow
	title={attributes.title}
	href={situationHref(attributes.reference)}
	{body}
	{status}
	reference={attributes.reference}
	{facts}
	aside={longRunning ? aside : undefined}
/>
