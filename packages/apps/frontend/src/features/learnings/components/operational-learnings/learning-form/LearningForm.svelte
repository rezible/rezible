<script lang="ts">
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Button } from "$components/ui/button";
	import * as Field from "$components/ui/field";
	import { Input } from "$components/ui/input";
	import * as NativeSelect from "$components/ui/native-select";
	import { Spinner } from "$components/ui/spinner";
	import { Textarea } from "$components/ui/textarea";

	import {
		LEARNING_BODY_MAX_LENGTH,
		LEARNING_KINDS,
		learningKindLabel,
	} from "$features/learnings/lib/learning";

	import { useLearningActions } from "../controller.svelte";

	const ctrl = useLearningActions();
	const idPrefix = "operational-learning";
</script>

<form
	class="flex flex-col gap-3"
	onsubmit={(event) => {
		event.preventDefault();
		ctrl.save();
	}}
>
	{#if ctrl.formError}
		<InlineAlert bind:error={ctrl.formError} />
	{/if}

	<fieldset disabled={ctrl.saving} class="flex min-w-0 flex-col gap-3">
		<div class="flex flex-wrap gap-3">
			<Field.Field class="w-44">
				<Field.Label for={`${idPrefix}-kind`}>Kind</Field.Label>
				<NativeSelect.Root id={`${idPrefix}-kind`} class="w-full" bind:value={ctrl.form.kind}>
					{#each LEARNING_KINDS as kind (kind)}
						<NativeSelect.Option value={kind}>{learningKindLabel(kind)}</NativeSelect.Option>
					{/each}
				</NativeSelect.Root>
			</Field.Field>

			<Field.Field class="w-44">
				<Field.Label for={`${idPrefix}-environment`}>Applies in</Field.Label>
				<NativeSelect.Root
					id={`${idPrefix}-environment`}
					class="w-full"
					bind:value={ctrl.form.environmentId}
				>
					<NativeSelect.Option value="">All environments</NativeSelect.Option>
					{#each ctrl.environments as environment (environment.id)}
						<NativeSelect.Option value={environment.id}>
							{environment.attributes.displayName}
						</NativeSelect.Option>
					{/each}
				</NativeSelect.Root>
			</Field.Field>
		</div>

		<Field.Field>
			<Field.Label for={`${idPrefix}-body`}>Learning</Field.Label>
			<Textarea
				id={`${idPrefix}-body`}
				rows={3}
				maxlength={LEARNING_BODY_MAX_LENGTH}
				placeholder="What someone working on this should know"
				bind:value={ctrl.form.body}
			/>
		</Field.Field>

		<Field.Field>
			<Field.Label for={`${idPrefix}-applicability`}>Applies when</Field.Label>
			<Input
				id={`${idPrefix}-applicability`}
				maxlength={LEARNING_BODY_MAX_LENGTH}
				placeholder="Optional"
				bind:value={ctrl.form.applicabilityConditions}
			/>
		</Field.Field>
	</fieldset>

	<div class="flex gap-2">
		<Button type="submit" size="sm" disabled={!ctrl.canSave}>
			{#if ctrl.saving}
				<Spinner data-icon="inline-start" />
			{/if}
			{#if ctrl.superseding}
				Replace learning
			{:else}
				Save learning
			{/if}
		</Button>
		<Button type="button" size="sm" variant="ghost" onclick={ctrl.closeForm}>Cancel</Button>
	</div>
</form>
