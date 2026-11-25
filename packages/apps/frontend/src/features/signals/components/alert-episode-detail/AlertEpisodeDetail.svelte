<script lang="ts">
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import { AlertEpisodeDetailController } from "./controller.svelte";

	type Props = {
		episodeId: string;
	};

	let { episodeId }: Props = $props();

	const controller = new AlertEpisodeDetailController(() => episodeId);
	const query = $derived(controller.episodeQuery);
</script>

{#if query.isPending}
	<div role="status">
		<dt class="text-muted-foreground">Firing windows</dt>
		<dd class="flex items-center gap-2 text-muted-foreground"><Spinner /> Loading firing windows</dd>
	</div>
{:else if query.isError && !query.data}
	<div role="alert">
		<dt class="text-muted-foreground">Firing windows</dt>
		<dd class="flex items-center justify-between gap-3">
			<span>Firing windows are unavailable.</span>
			<Button variant="outline" size="sm" onclick={controller.retry}>Retry</Button>
		</dd>
	</div>
{:else}
	{#each controller.windows as window (window.key)}
		<div>
			<dt class="text-muted-foreground">{window.label}</dt>
			<dd class="whitespace-pre-wrap wrap-anywhere">{window.description}</dd>
		</div>
	{/each}
{/if}
