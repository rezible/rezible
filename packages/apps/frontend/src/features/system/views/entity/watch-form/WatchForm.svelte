<script lang="ts">
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Button } from "$components/ui/button";
	import * as Field from "$components/ui/field";
	import { Input } from "$components/ui/input";
	import * as NativeSelect from "$components/ui/native-select";
	import { Textarea } from "$components/ui/textarea";
	import { Spinner } from "$components/ui/spinner";

	import { readEstimateText } from "$features/system/lib/watches/watches";

	import MatcherList from "../matcher-list/MatcherList.svelte";
	import { useEntityViewController } from "../controller.svelte";

	const ctrl = useEntityViewController();
	const idPrefix = "entity-watch";
</script>

<form
	class="flex flex-col gap-4"
	onsubmit={(event) => {
		event.preventDefault();
		ctrl.save();
	}}
>
	{#if ctrl.saveError}
		<InlineAlert bind:error={ctrl.saveError} />
	{/if}

	<fieldset disabled={ctrl.saving} class="flex min-w-0 flex-col gap-4">
		<Field.Field class="w-80">
			<Field.Label for={`${idPrefix}-title`}>Title</Field.Label>
			<Input
				id={`${idPrefix}-title`}
				required
				maxlength={200}
				placeholder="Checkout error rate"
				bind:value={ctrl.form.title}
			/>
		</Field.Field>

		<Field.Field>
			<Field.Label for={`${idPrefix}-reasoning`}>Reasoning</Field.Label>
			<Textarea
				id={`${idPrefix}-reasoning`}
				rows={2}
				maxlength={4000}
				placeholder="Why deployments of this entity are worth watching"
				bind:value={ctrl.form.reasoning}
			/>
			<Field.Description>Optional.</Field.Description>
		</Field.Field>

		<div class="flex flex-wrap gap-4">
			<Field.Field class="w-56">
				<Field.Label for={`${idPrefix}-environment`}>Environment</Field.Label>
				<NativeSelect.Root
					id={`${idPrefix}-environment`}
					class="w-full"
					disabled={!ctrl.isNew}
					bind:value={ctrl.form.environmentId}
				>
					{#each ctrl.watchedEnvironments as environment (environment.id)}
						<NativeSelect.Option value={environment.id}>
							{environment.attributes.displayName}
						</NativeSelect.Option>
					{/each}
				</NativeSelect.Root>
			</Field.Field>

			<Field.Field class="w-56">
				<Field.Label for={`${idPrefix}-integration`}>Metrics installation</Field.Label>
				<NativeSelect.Root
					id={`${idPrefix}-integration`}
					class="w-full"
					bind:value={ctrl.form.integrationId}
				>
					{#each ctrl.metricInstallations as installation (installation.id)}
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
				bind:value={ctrl.form.requestMetric}
			/>
			<Field.Description>A Prometheus counter of handled requests.</Field.Description>
		</Field.Field>

		<MatcherList
			label="Service matchers"
			idPrefix={`${idPrefix}-service`}
			max={8}
			bind:matchers={ctrl.form.serviceMatchers}
		/>

		<Field.Field class="w-80">
			<Field.Label for={`${idPrefix}-error-kind`}>Errors</Field.Label>
			<NativeSelect.Root id={`${idPrefix}-error-kind`} class="w-full" bind:value={ctrl.form.errorKind}>
				<NativeSelect.Option value="label_match">Requests matching labels</NativeSelect.Option>
				<NativeSelect.Option value="separate_counter">A separate error counter</NativeSelect.Option>
			</NativeSelect.Root>
		</Field.Field>

		{#if ctrl.form.errorKind === "label_match"}
			<MatcherList
				label="Error matchers"
				idPrefix={`${idPrefix}-error`}
				max={4}
				bind:matchers={ctrl.form.errorMatchers}
			/>
		{:else}
			<Field.Field class="w-80">
				<Field.Label for={`${idPrefix}-error-metric`}>Error counter</Field.Label>
				<Input
					id={`${idPrefix}-error-metric`}
					class="font-mono"
					placeholder="http_errors_total"
					bind:value={ctrl.form.errorMetric}
				/>
				<Field.Description>Read with the service matchers.</Field.Description>
			</Field.Field>
		{/if}
	</fieldset>

	{#if ctrl.readEstimate}
		<p class="text-xs text-muted-foreground">
			Shadow mode reads {readEstimateText(ctrl.readEstimate)}.
		</p>
	{/if}

	<div class="flex items-center gap-2">
		<Button type="submit" size="sm" disabled={ctrl.saving}>
			{#if ctrl.saving}
				<Spinner />
			{/if}
			Save and verify
		</Button>
		<Button type="button" variant="ghost" size="sm" onclick={ctrl.cancelEdit}>Cancel</Button>
	</div>
</form>
