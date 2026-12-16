<script lang="ts">
	import RiDeleteBinLine from "remixicon-svelte/icons/delete-bin-line";

	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Button } from "$components/ui/button";
	import * as Field from "$components/ui/field";
	import { Input } from "$components/ui/input";
	import * as NativeSelect from "$components/ui/native-select";
	import { Spinner } from "$components/ui/spinner";
	import { Textarea } from "$components/ui/textarea";
	import {
		invalidationText,
		roundedStoredMaximum,
		type HealthCheckDraft,
	} from "$features/system/lib/health/health";

	import MatcherList from "../../../matcher-list/MatcherList.svelte";
	import { useEntityHealthController } from "../../controller.svelte";
	import BindingPreview from "../binding-preview/BindingPreview.svelte";
	import { useHealthEditorController } from "../controller.svelte";

	type Props = {
		draft: HealthCheckDraft;
		canRemove: boolean;
	};
	let { draft = $bindable(), canRemove }: Props = $props();

	const health = useEntityHealthController();
	const editor = useHealthEditorController();

	const idPrefix = $derived(`health-check-${draft.key}`);
	const draftState = $derived(editor.draftStates[draft.key]);
	const previewing = $derived(editor.previewingKey === draft.key);
	const scopeText = $derived(
		`${health.entityName} in ${health.environmentName}, ${health.segmentName(draft.segmentId || undefined).toLowerCase()}`
	);
	const storedMaximum = $derived(roundedStoredMaximum(draft));
	const showPreviewError = $derived(editor.previewErrorKey === draft.key);
	// A saved segment or installation that is no longer active stays selected, shown as such, until changed.
	const segmentMissing = $derived(draft.segmentId !== "" && !health.hasSegment(draft.segmentId));
	const installationMissing = $derived(
		draft.integrationId !== "" && !health.hasInstallation(draft.integrationId)
	);
	const installationPlaceholder = $derived.by(() => {
		if (!health.installationsLoaded) {
			return "Loading installations…";
		}
		if (installationMissing) {
			return "Removed installation";
		}
		return "Choose an installation";
	});
</script>

<fieldset class="flex min-w-0 flex-col gap-4 py-4">
	<legend class="sr-only">{draft.name || "New check"}</legend>
	<div class="flex flex-wrap items-end gap-4">
		<Field.Field class="w-72">
			<Field.Label for={`${idPrefix}-name`}>Name</Field.Label>
			<Input
				id={`${idPrefix}-name`}
				required
				maxlength={200}
				placeholder="Checkout errors"
				bind:value={draft.name}
			/>
		</Field.Field>
		{#if canRemove}
			<Button variant="ghost" size="sm" class="ml-auto" onclick={() => editor.removeCheck(draft.key)}>
				<RiDeleteBinLine data-icon="inline-start" />
				Remove check
			</Button>
		{/if}
	</div>

	<Field.Field>
		<Field.Label for={`${idPrefix}-responsibility`}>Responsibility</Field.Label>
		<Textarea
			id={`${idPrefix}-responsibility`}
			rows={2}
			maxlength={4000}
			placeholder="What this entity is responsible for in this environment"
			bind:value={draft.responsibility}
		/>
		<Field.Description>Optional.</Field.Description>
	</Field.Field>

	<div class="flex flex-wrap gap-4">
		<Field.Field class="w-40">
			<Field.Label for={`${idPrefix}-max-error`}>Maximum errors (%)</Field.Label>
			<Input
				id={`${idPrefix}-max-error`}
				inputmode="decimal"
				class="tabular-nums"
				bind:value={draft.maxErrorPercent}
			/>
			{#if storedMaximum}
				<Field.Description>Rounded; {storedMaximum}% is kept unless edited.</Field.Description>
			{/if}
		</Field.Field>
		<Field.Field class="w-48">
			<Field.Label for={`${idPrefix}-min-requests`}>Minimum requests</Field.Label>
			<Input
				id={`${idPrefix}-min-requests`}
				inputmode="decimal"
				class="tabular-nums"
				placeholder="100"
				bind:value={draft.minRequests}
			/>
		</Field.Field>
	</div>
	<p class="-mt-2 text-xs text-muted-foreground">
		Each 5-minute bucket is judged separately. A bucket below the minimum requests is a gap, never a
		breach.
	</p>
	{#if draftState.ruleError}
		<p class="-mt-2 text-xs text-destructive">{draftState.ruleError}</p>
	{/if}

	<div class="flex flex-wrap gap-4">
		<Field.Field class="w-56">
			<Field.Label for={`${idPrefix}-segment`}>Segment</Field.Label>
			<NativeSelect.Root id={`${idPrefix}-segment`} class="w-full" bind:value={draft.segmentId}>
				<NativeSelect.Option value="">Whole environment</NativeSelect.Option>
				{#if segmentMissing}
					<NativeSelect.Option value={draft.segmentId} disabled>
						Archived segment
					</NativeSelect.Option>
				{/if}
				{#each health.segments as segment (segment.id)}
					<NativeSelect.Option value={segment.id}>
						{segment.attributes.displayName}
					</NativeSelect.Option>
				{/each}
			</NativeSelect.Root>
		</Field.Field>
		<Field.Field class="w-56">
			<Field.Label for={`${idPrefix}-integration`}>Metrics installation</Field.Label>
			<NativeSelect.Root id={`${idPrefix}-integration`} class="w-full" bind:value={draft.integrationId}>
				{#if draft.integrationId === "" || installationMissing}
					<NativeSelect.Option value={draft.integrationId} disabled>
						{installationPlaceholder}
					</NativeSelect.Option>
				{/if}
				{#each health.metricInstallations as installation (installation.id)}
					<NativeSelect.Option value={installation.id}>
						{installation.attributes.displayName}
					</NativeSelect.Option>
				{/each}
			</NativeSelect.Root>
		</Field.Field>
	</div>

	<Field.Field class="w-80">
		<Field.Label for={`${idPrefix}-request-metric`}>Request counter</Field.Label>
		<Input
			id={`${idPrefix}-request-metric`}
			class="font-mono"
			placeholder="http_requests_total"
			bind:value={draft.requestMetric}
		/>
	</Field.Field>

	<MatcherList
		label="Service matchers"
		idPrefix={`${idPrefix}-service`}
		max={8}
		bind:matchers={draft.serviceMatchers}
	/>

	<Field.Field class="w-80">
		<Field.Label for={`${idPrefix}-error-kind`}>Errors</Field.Label>
		<NativeSelect.Root id={`${idPrefix}-error-kind`} class="w-full" bind:value={draft.errorKind}>
			<NativeSelect.Option value="label_match">Requests matching labels</NativeSelect.Option>
			<NativeSelect.Option value="separate_counter">A separate error counter</NativeSelect.Option>
		</NativeSelect.Root>
	</Field.Field>

	{#if draft.errorKind === "label_match"}
		<MatcherList
			label="Error matchers"
			idPrefix={`${idPrefix}-error`}
			max={4}
			bind:matchers={draft.errorMatchers}
		/>
	{:else}
		<Field.Field class="w-80">
			<Field.Label for={`${idPrefix}-error-metric`}>Error counter</Field.Label>
			<Input
				id={`${idPrefix}-error-metric`}
				class="font-mono"
				placeholder="http_errors_total"
				bind:value={draft.errorMetric}
			/>
			<Field.Description>Read with the service matchers.</Field.Description>
		</Field.Field>
	{/if}

	<div class="flex flex-col gap-2">
		{#if draftState.binding === "new"}
			<p class="text-xs text-muted-foreground">
				Preview the read and confirm the scope it isolates before saving.
			</p>
		{:else if draftState.binding === "changed"}
			<p class="text-xs text-muted-foreground">
				The read changed. Preview it and confirm the scope it isolates before saving.
			</p>
		{:else if draftState.binding === "invalid" && draftState.invalidation}
			<p class="text-xs text-status-danger-foreground">
				{invalidationText(draftState.invalidation)}. The saved read no longer counts as verified.
				{#if draftState.needsConfirmation}
					Preview it and confirm its scope again to poll.
				{:else}
					It can be saved without polling as it is; preview it and confirm its scope again before it
					polls.
				{/if}
			</p>
		{:else}
			<p class="text-xs text-muted-foreground">
				The read is unchanged; its confirmed scope is kept. A threshold edit needs no new preview.
			</p>
		{/if}
		<div>
			<Button
				variant="outline"
				size="sm"
				disabled={editor.previewBusy || draft.integrationId === "" || installationMissing}
				onclick={() => editor.preview(draft)}
			>
				{#if previewing}
					<Spinner data-icon="inline-start" />
				{/if}
				Preview read
			</Button>
		</div>
		{#if showPreviewError}
			<InlineAlert bind:error={editor.previewError} />
		{/if}
		{#if draftState.preview}
			<BindingPreview
				preview={draftState.preview}
				confirmed={draftState.confirmed}
				{scopeText}
				{idPrefix}
				onConfirmedChange={(confirmed) => editor.setConfirmed(draft.key, confirmed)}
			/>
		{/if}
	</div>
</fieldset>
