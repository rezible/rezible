<script lang="ts">
	import * as AlertDialog from "$components/ui/alert-dialog";
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import { interruptionCopy } from "$features/system/lib/health/health";

	import { useHealthEditorController } from "../controller.svelte";

	const editor = useHealthEditorController();

	const checkCount = $derived(editor.drafts.length);
	const checksText = $derived(checkCount === 1 ? "the check" : `all ${checkCount} checks`);
	const pollMinutes = $derived(editor.view.cost.pollMinutes);
	const copy = $derived(
		interruptionCopy(
			editor.enabled,
			editor.view.profile?.enabled === true,
			editor.resetsCurrentHealth,
			editor.nextVersion
		)
	);
</script>

<AlertDialog.Root bind:open={editor.interruptionOpen}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title>{copy.title}</AlertDialog.Title>
			<AlertDialog.Description>
				{#if editor.resetsCurrentHealth}
					Saving a change starts version {editor.nextVersion}. Current health of {checksText} resets to
					unknown, and no earlier measurement counts toward it. Recorded history is kept.
				{:else if editor.isNew}
					Saving creates the profile at version 1.
				{:else}
					Saving a change starts version {editor.nextVersion}. No check has current evidence to
					reset.
				{/if}
			</AlertDialog.Description>
		</AlertDialog.Header>
		<p class="text-sm">
			{#if editor.enabled}
				Each check takes its first sample after one full {pollMinutes}-minute window and the ingestion
				delay. The entity's health stays unknown until then.
			{:else}
				Polling stops. The entity's health stays unknown until the profile is enabled again.
			{/if}
		</p>
		<AlertDialog.Footer>
			<AlertDialog.Cancel disabled={editor.saving}>Keep editing</AlertDialog.Cancel>
			<Button disabled={editor.saving} onclick={editor.save}>
				{#if editor.saving}
					<Spinner data-icon="inline-start" />
				{/if}
				{copy.confirmLabel}
			</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
