<script lang="ts">
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import { useInvestigationRunController } from "./investigation-run.svelte";

	const run = useInvestigationRunController();
	const retrying = $derived(run.retryMutation.isPending || run.retryReconciling);
	const visible = $derived(run.retryAvailable || !!run.retryMessage || !!run.retryError);
</script>

{#if visible}
	<div class="flex flex-col items-start gap-2">
		{#if run.retryAvailable && run.retryNeedsRefresh}
			<Button
				variant="outline"
				size="sm"
				disabled={run.retryReconciling}
				onclick={run.refreshRetryStatus}
			>
				{#if run.retryReconciling}
					<Spinner data-icon="inline-start" />
					Refreshing status
				{:else}
					Refresh status
				{/if}
			</Button>
		{:else if run.retryAvailable}
			<Button
				variant="outline"
				size="sm"
				disabled={run.retryDisabled}
				onclick={run.retryLatestFailedTurn}
			>
				{#if retrying}
					<Spinner data-icon="inline-start" />
					Retrying
				{:else}
					Retry investigation
				{/if}
			</Button>
		{/if}
		{#if run.retryMessage}
			<p class="text-sm text-muted-foreground">{run.retryMessage}</p>
		{/if}
		{#if run.retryError}
			<Alert.Root variant="destructive">
				<Alert.Title>Retry status needs attention</Alert.Title>
				<Alert.Description>{run.retryError}</Alert.Description>
			</Alert.Root>
		{/if}
	</div>
{/if}
