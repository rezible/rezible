<script lang="ts">
	import type { IntegrationInstallation } from "$lib/api";

	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import * as Field from "$components/ui/field";
	import { Input } from "$components/ui/input";

	import SettingsFormActions from "$features/settings/components/settings-form-actions/SettingsFormActions.svelte";
	import type { IntegrationSettingsForms } from "$features/settings/lib/integrationSettingsForms.svelte";

	import type { AlertmanagerSettings } from "./alertmanagerSettings";

	type Props = {
		installation: IntegrationInstallation;
		forms: IntegrationSettingsForms<AlertmanagerSettings>;
	};
	const { installation, forms }: Props = $props();

	const draft = $derived(forms.draftFor(installation.id));
	const saving = $derived(forms.savingId === installation.id);
	const saveError = $derived(forms.saveError(installation.id));
	const fieldErrors = $derived(forms.fieldErrors(installation.id));
	const serviceLabelsError = $derived(fieldErrors.serviceLabels);
	const environmentLabelsError = $derived(fieldErrors.environmentLabels);

	const serviceInputId = $derived(`alertmanager-service-labels-${installation.id}`);
	const environmentInputId = $derived(`alertmanager-environment-labels-${installation.id}`);
</script>

{#if draft}
	<div class="flex flex-col gap-4">
		<Field.Field data-invalid={!!serviceLabelsError}>
			<Field.Label for={serviceInputId}>Service labels</Field.Label>
			<Input
				id={serviceInputId}
				class="font-mono text-xs"
				bind:value={draft.value.values.serviceLabels}
				aria-invalid={!!serviceLabelsError}
			/>
			<Field.Description>
				Labels that name an alert's service, tried in order. Leave empty to attach no services.
			</Field.Description>
			<Field.Description>
				Changing service labels affects subsequent deliveries. Some active alerts may remain under
				their previous service until they expire.
			</Field.Description>
			{#if serviceLabelsError}
				<Field.Error>{serviceLabelsError}</Field.Error>
			{/if}
		</Field.Field>

		<Field.Field data-invalid={!!environmentLabelsError}>
			<Field.Label for={environmentInputId}>Environment labels</Field.Label>
			<Input
				id={environmentInputId}
				class="font-mono text-xs"
				bind:value={draft.value.values.environmentLabels}
				aria-invalid={!!environmentLabelsError}
			/>
			<Field.Description>
				Labels that name an alert's environment, tried in order; the first with a value is shown on
				the situation and its notice. Leave empty to show no environment.
			</Field.Description>
			{#if environmentLabelsError}
				<Field.Error>{environmentLabelsError}</Field.Error>
			{/if}
		</Field.Field>

		{#if saveError}
			<InlineAlert error={saveError} dismissable={false} />
		{/if}

		<SettingsFormActions
			dirty={draft.dirty}
			pending={saving}
			saveDisabled={!!serviceLabelsError || !!environmentLabelsError}
			onSave={() => forms.save(installation)}
			onCancel={() => forms.cancel(installation.id)}
		/>
	</div>
{/if}
