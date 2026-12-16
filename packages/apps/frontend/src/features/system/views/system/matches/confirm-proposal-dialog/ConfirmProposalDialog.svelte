<script lang="ts">
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingIndicator from "$components/layout/loading-indicator/LoadingIndicator.svelte";
	import * as AlertDialog from "$components/ui/alert-dialog";
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import { useMatchesController } from "../controller.svelte";

	const controller = useMatchesController();

	const question = $derived(controller.confirmCandidateQuestion);
	const implies = $derived(controller.confirmCandidateImplies);
	const impact = $derived(controller.confirmCandidateImpact);
</script>

<AlertDialog.Root
	bind:open={
		() => controller.confirmOpen,
		(open) => {
			if (!open) {
				controller.cancelConfirm();
			}
		}
	}
	onOpenChangeComplete={controller.confirmDialogSettled}
>
	<AlertDialog.Content>
		{#if question}
			<AlertDialog.Header>
				<AlertDialog.Title>{question.title}</AlertDialog.Title>
				<AlertDialog.Description>{question.consequence}</AlertDialog.Description>
			</AlertDialog.Header>

			{#if implies.length > 0}
				<div class="space-y-1 text-sm">
					<p class="font-medium">This also settles:</p>
					<ul class="list-disc space-y-0.5 pl-5">
						{#each implies as implied (implied.key)}
							<li>
								{implied.values}
								{#if implied.rejection}
									<span class="text-muted-foreground">({implied.rejection})</span>
								{/if}
							</li>
						{/each}
					</ul>
				</div>
			{/if}

			{#if impact}
				<div class="space-y-1 text-sm">
					<p>{impact.survivor}</p>
					{#if impact.moves.length > 0}
						<p class="font-medium">Affected records, moved to it:</p>
						<ul class="list-disc space-y-0.5 pl-5">
							{#each impact.moves as move (move)}
								<li>{move}</li>
							{/each}
						</ul>
						<p class="text-xs text-muted-foreground">
							A record it already has is consolidated with the moved one rather than duplicated.
						</p>
					{/if}
					{#if impact.retiredHealthProfiles}
						<p>{impact.retiredHealthProfiles}</p>
					{/if}
				</div>
			{/if}
		{:else if controller.confirmCandidateLoading}
			<AlertDialog.Header>
				<AlertDialog.Title>Confirm match</AlertDialog.Title>
			</AlertDialog.Header>
			<LoadingIndicator />
		{:else}
			<AlertDialog.Header>
				<AlertDialog.Title>Confirm match</AlertDialog.Title>
			</AlertDialog.Header>
			<InlineAlert error={controller.confirmCandidateLoadError} dismissable={false} />
		{/if}

		{#if controller.confirmError}
			<InlineAlert error={controller.confirmError} dismissable={false} />
		{/if}

		<AlertDialog.Footer>
			<AlertDialog.Cancel disabled={controller.confirming}>Cancel</AlertDialog.Cancel>
			<Button disabled={!controller.canMerge} onclick={controller.confirm}>
				{#if controller.confirming}
					<Spinner />
				{/if}
				Merge
			</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
