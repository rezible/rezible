<script lang="ts">
	import { Button } from "$components/ui/button";
	import { Input } from "$components/ui/input";
	import type { OperationalLearning } from "$lib/api";

	import { useLearningActions } from "../controller.svelte";

	type Props = { learning: OperationalLearning };
	const { learning }: Props = $props();

	const ctrl = useLearningActions();

	const retiring = $derived(ctrl.retiringId === learning.id);
	const proposedReplacement = $derived(learning.attributes.proposedReplacement);
</script>

{#if retiring}
	<form
		class="flex flex-wrap items-center gap-2"
		onsubmit={(event) => {
			event.preventDefault();
			ctrl.retire();
		}}
	>
		<Input
			class="h-8 min-w-48 flex-1"
			placeholder="Why it no longer holds (optional)"
			aria-label="Reason for retiring"
			bind:value={ctrl.retireReason}
		/>
		<Button type="submit" size="sm" variant="destructive" disabled={ctrl.acting}>Retire</Button>
		<Button type="button" size="sm" variant="ghost" onclick={ctrl.cancelRetire}>Cancel</Button>
	</form>
{:else}
	<div class="flex flex-wrap gap-2">
		<Button size="sm" variant="outline" disabled={ctrl.acting} onclick={() => ctrl.confirm(learning)}>
			Still true
		</Button>
		{#if proposedReplacement}
			<Button
				size="sm"
				variant="outline"
				disabled={ctrl.acting}
				title={proposedReplacement}
				onclick={() => ctrl.acceptProposed(learning)}
			>
				Accept new finding
			</Button>
		{/if}
		<Button size="sm" variant="outline" onclick={() => ctrl.openSupersede(learning)}>Edit</Button>
		<Button size="sm" variant="outline" onclick={() => ctrl.startRetire(learning)}>Retire</Button>
	</div>
{/if}
