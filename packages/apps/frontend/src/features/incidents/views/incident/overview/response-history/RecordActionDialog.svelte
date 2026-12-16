<script lang="ts">
	import ErrorAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Button } from "$components/ui/button";
	import * as Dialog from "$components/ui/dialog";
	import { Input } from "$components/ui/input";
	import { Label } from "$components/ui/label";
	import * as NativeSelect from "$components/ui/native-select";
	import { Spinner } from "$components/ui/spinner";
	import { Textarea } from "$components/ui/textarea";
	import { INCIDENT_ACTION_KIND_OPTIONS } from "$features/incidents/lib/actions";
	import { useResponseHistoryController } from "./controller.svelte";

	const history = useResponseHistoryController();
	const actionDraft = $derived(history.actionDraft);
</script>

<Dialog.Root
	open={!!actionDraft}
	onOpenChange={(open) => {
		if (!open) {
			history.closeActionDialog();
		}
	}}
>
	<Dialog.Content class="sm:max-w-[480px]">
		{#if actionDraft}
			<form
				class="flex flex-col gap-4"
				onsubmit={(event) => {
					event.preventDefault();
					history.submitAction();
				}}
			>
				<Dialog.Header>
					<Dialog.Title>Record action</Dialog.Title>
					<Dialog.Description>
						Record something a responder did during the incident, and what came of it.
					</Dialog.Description>
				</Dialog.Header>
				<div class="flex flex-col gap-2">
					<Label for="incident-action-title">What was done</Label>
					<Input
						id="incident-action-title"
						maxlength={150}
						required
						bind:value={actionDraft.title}
					/>
				</div>
				<div class="grid gap-4 sm:grid-cols-2">
					<div class="flex flex-col gap-2">
						<Label for="incident-action-kind">Kind</Label>
						<NativeSelect.Root id="incident-action-kind" bind:value={actionDraft.kind}>
							{#each INCIDENT_ACTION_KIND_OPTIONS as option (option.value)}
								<NativeSelect.Option value={option.value}>{option.label}</NativeSelect.Option>
							{/each}
						</NativeSelect.Root>
					</div>
					<div class="flex flex-col gap-2">
						<Label for="incident-action-time">When</Label>
						<Input
							id="incident-action-time"
							type="datetime-local"
							required
							bind:value={actionDraft.time}
						/>
					</div>
				</div>
				<div class="flex flex-col gap-2">
					<Label for="incident-action-body">Details</Label>
					<Textarea
						id="incident-action-body"
						rows={3}
						placeholder="Optional: what it changed, or what was seen afterwards"
						bind:value={actionDraft.body}
					/>
				</div>
				<ErrorAlert error={history.actionError} dismissable={false} />
				<Dialog.Footer>
					<Button type="button" variant="ghost" onclick={history.closeActionDialog}>Cancel</Button>
					<Button type="submit" disabled={history.recordPending}>
						{#if history.recordPending}
							<Spinner data-icon="inline-start" />
						{/if}
						Record
					</Button>
				</Dialog.Footer>
			</form>
		{/if}
	</Dialog.Content>
</Dialog.Root>
