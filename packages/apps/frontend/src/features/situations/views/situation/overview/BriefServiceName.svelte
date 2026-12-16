<script lang="ts">
	import * as Tooltip from "$components/ui/tooltip";
	import type { BriefServiceView } from "$features/situations/lib/brief";
	import { proposedMatchPath } from "$features/system/lib/catalogue/links";

	type Props = {
		service: BriefServiceView;
		/** Links the name, such as to the service's catalogue page. */
		href?: string;
	};
	const { service, href }: Props = $props();
</script>

<div class="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
	{#if href}
		<a
			{href}
			class="rounded-sm text-sm font-medium text-foreground underline-offset-4 wrap-anywhere hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
		>
			{service.name}
		</a>
	{:else}
		<span class="text-sm font-medium wrap-anywhere">{service.name}</span>
	{/if}
	{#each service.unconfirmedMatches as match (match.key)}
		<Tooltip.Root>
			<Tooltip.Trigger>
				{#snippet child({ props })}
					<a
						{...props}
						href={proposedMatchPath(match.proposalId)}
						class="text-xs text-muted-foreground underline decoration-dotted underline-offset-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
					>
						{match.label}
					</a>
				{/snippet}
			</Tooltip.Trigger>
			<Tooltip.Content class="max-w-80">
				<p>{match.rationale}</p>
			</Tooltip.Content>
		</Tooltip.Root>
	{/each}
</div>
