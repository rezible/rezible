<script lang="ts">
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";

	import { AlertmanagerServiceMatchesController } from "./alertmanagerServiceMatches.svelte";

	type Props = { installationId: string };
	const { installationId }: Props = $props();

	const controller = new AlertmanagerServiceMatchesController(() => installationId);
</script>

<div class="flex flex-col gap-2">
	<h3 class="text-sm font-medium">Recent alerts</h3>
	<LoadingQueryWrapper query={controller.query} feedback="quiet">
		{#snippet view()}
			{#if controller.view?.kind === "alerts"}
				<p class="text-sm">{controller.view.message}</p>
				{#if controller.view.unmatchedLabels.length}
					<p class="text-sm text-muted-foreground">
						Labels on the alerts that named no service. Add the one that names a service to the
						service labels.
					</p>
					<ul class="flex flex-wrap gap-1.5" aria-label="Labels on alerts without a service">
						{#each controller.view.unmatchedLabels as label (label.name)}
							<li class="rounded-sm border bg-muted px-1.5 py-0.5 font-mono text-xs">
								{label.name}
								<span class="text-muted-foreground tabular-nums">{label.alerts}</span>
							</li>
						{/each}
					</ul>
				{/if}
			{:else if controller.view}
				<p class="text-sm text-muted-foreground">{controller.view.message}</p>
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
</div>
