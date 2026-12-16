<script lang="ts">
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import type { AliasView } from "$features/system/lib/catalogue/proposals";

	type Props = {
		aliases: AliasView[];
		/** The entity's display name; an alias with the same name reads as matching. */
		entityName?: string;
	};
	const { aliases, entityName }: Props = $props();
</script>

<div class="@container/aliases flex flex-col gap-1 text-xs">
	{#if aliases.length > 0}
		<div
			aria-hidden="true"
			class="hidden grid-cols-[6.5rem_minmax(0,1fr)_auto] gap-x-3 pb-1 text-xs text-muted-foreground @min-[340px]/aliases:grid"
		>
			<span>Source</span>
			<span>Alias</span>
			<span>Last seen</span>
		</div>
	{/if}
	<ul class="divide-y divide-border/60">
		{#each aliases as alias (alias.key)}
			<li
				class="grid grid-cols-1 gap-x-3 gap-y-0.5 py-2 first:pt-0 last:pb-0 @min-[340px]/aliases:grid-cols-[6.5rem_minmax(0,1fr)_auto] @min-[340px]/aliases:items-baseline"
			>
				<span class="font-medium text-foreground">{alias.integration}</span>
				<div class="min-w-0">
					{#if alias.name !== entityName}
						<code class="font-mono text-foreground wrap-anywhere">{alias.name}</code>
					{:else}
						<span class="text-muted-foreground">Same name</span>
					{/if}
					{#if alias.mergedNote}
						<p class="mt-0.5 text-muted-foreground">{alias.mergedNote}</p>
					{/if}
				</div>
				<span class="text-muted-foreground tabular-nums">
					{#if alias.lastRecordedAt}
						<Timestamp value={alias.lastRecordedAt} style="compact" />
					{:else}
						<span aria-hidden="true">—</span>
						<span class="sr-only">Not recorded</span>
					{/if}
				</span>
			</li>
		{:else}
			<li class="text-muted-foreground">No sources</li>
		{/each}
	</ul>
</div>
