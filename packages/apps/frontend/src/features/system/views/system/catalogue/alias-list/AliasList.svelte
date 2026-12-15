<script lang="ts">
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import type { AliasView } from "$features/system/lib/catalogue/proposals";

	type Props = {
		aliases: AliasView[];
		/** The entity's display name; an alias with the same name reads only as its source. */
		entityName?: string;
	};
	const { aliases, entityName }: Props = $props();
</script>

<ul class="space-y-1 text-xs text-muted-foreground">
	{#each aliases as alias (alias.key)}
		<li>
			{#if alias.name !== entityName}
				<span class="font-medium text-foreground">{alias.integration}</span>
				<span>names it</span>
				<code class="text-foreground">{alias.name}</code>
			{:else}
				<span>From</span>
				<span class="font-medium text-foreground">{alias.integration}</span>
			{/if}
			{#if alias.lastRecordedAt}
				<span>· last recorded <Timestamp value={alias.lastRecordedAt} style="compact" /></span>
			{:else}
				<span>· nothing recorded</span>
			{/if}
			{#if alias.mergedNote}
				<div>{alias.mergedNote}</div>
			{/if}
		</li>
	{:else}
		<li>No sources</li>
	{/each}
</ul>
