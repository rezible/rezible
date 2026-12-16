<script lang="ts">
	import { Badge } from "$components/ui/badge";
	import type { EntityRowView } from "$features/system/lib/catalogue/proposals";
	import { proposedMatchPath } from "$features/system/lib/catalogue/links";
	import { entityHref } from "$features/system/lib/routes";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";

	type Props = { entity: EntityRowView };
	const { entity }: Props = $props();

	const possibleMatchPath = $derived(
		entity.possibleMatchProposalId ? proposedMatchPath(entity.possibleMatchProposalId) : undefined
	);
</script>

<li class="flex min-h-[60px] flex-col gap-1 px-4 py-3">
	<div class="flex min-w-0 items-center gap-2">
		<a
			href={entityHref(entity.id)}
			class="type-title min-w-0 truncate rounded-sm underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
		>
			{entity.displayName}
		</a>
		<Badge variant="neutral" class="shrink-0">{entity.kind}</Badge>
		{#if possibleMatchPath}
			<a
				href={possibleMatchPath}
				class="shrink-0 rounded-sm text-xs text-muted-foreground underline underline-offset-4 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				Possible match
				<span class="sr-only">for {entity.displayName}</span>
			</a>
		{/if}
	</div>
	{#if entity.values.length > 0}
		<div class="flex flex-wrap gap-1.5 text-xs text-muted-foreground">
			{#each entity.values as value (value)}
				<code class="font-mono select-all wrap-anywhere">{value}</code>
			{/each}
		</div>
	{/if}
	<!-- One line per source: where the entity is known from, under which name, and when it was last seen. -->
	<ul class="flex flex-col gap-0.5 text-xs text-muted-foreground" aria-label="Sources">
		{#each entity.aliases as alias (alias.key)}
			<li class="wrap-anywhere">
				<span class="text-foreground">{alias.integration}</span>
				·
				{#if alias.name === entity.displayName}
					same name
				{:else}
					as <code class="font-mono text-foreground">{alias.name}</code>
				{/if}
				{#if alias.lastRecordedAt}
					· seen <Timestamp value={alias.lastRecordedAt} style="compact" />
				{/if}
				{#if alias.mergedNote}
					· {alias.mergedNote}
				{/if}
			</li>
		{:else}
			<li>No sources</li>
		{/each}
	</ul>
</li>
