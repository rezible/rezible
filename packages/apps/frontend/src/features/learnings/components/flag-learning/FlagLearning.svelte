<script lang="ts">
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Button } from "$components/ui/button";
	import * as Popover from "$components/ui/popover";
	import { Textarea } from "$components/ui/textarea";

	import { FlagLearningController } from "./controller.svelte";

	type Props = { learningId: string };
	const { learningId }: Props = $props();

	const ctrl = new FlagLearningController(() => learningId);
</script>

<Popover.Root bind:open={ctrl.open}>
	<Popover.Trigger>
		{#snippet child({ props })}
			<Button {...props} size="xs" variant="ghost">Flag wrong / stale</Button>
		{/snippet}
	</Popover.Trigger>
	<Popover.Content align="start" class="flex w-96 max-w-[calc(100vw-2rem)] flex-col gap-2 p-3">
		<form
			class="flex flex-col gap-2"
			onsubmit={(event) => {
				event.preventDefault();
				ctrl.submit();
			}}
		>
			<Textarea
				class="min-h-16 text-sm"
				placeholder="What is wrong or out of date (optional)"
				aria-label="Why the learning is wrong or stale"
				maxlength={2000}
				bind:value={ctrl.rationale}
			/>
			<Textarea
				class="min-h-16 text-sm"
				placeholder="What it should say instead (optional)"
				aria-label="Proposed replacement"
				maxlength={2000}
				bind:value={ctrl.proposedBody}
			/>
			{#if ctrl.error}
				<InlineAlert bind:error={ctrl.error} />
			{/if}
			<div class="flex justify-end gap-2">
				<Button type="button" size="sm" variant="ghost" onclick={() => (ctrl.open = false)}>
					Cancel
				</Button>
				<Button type="submit" size="sm" disabled={ctrl.flagging}>Flag for review</Button>
			</div>
		</form>
	</Popover.Content>
</Popover.Root>
