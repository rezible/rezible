<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";
	import ErrorAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Button } from "$components/ui/button";
	import * as Dialog from "$components/ui/dialog";
	import * as Field from "$components/ui/field";
	import { Input } from "$components/ui/input";
	import * as NativeSelect from "$components/ui/native-select";
	import { Spinner } from "$components/ui/spinner";
	import { Textarea } from "$components/ui/textarea";
	import {
		REPORT_DESCRIPTION_MAX_LENGTH,
		REPORT_TITLE_MAX_LENGTH,
		ReportSituationDialog,
	} from "./reportSituationDialog.svelte";

	const dialog = new ReportSituationDialog();
	const idPrefix = "report-situation";
</script>

<Button onclick={dialog.openDialog}>
	<RiAddLine aria-hidden="true" />
	Report situation
</Button>

<Dialog.Root bind:open={dialog.open}>
	<Dialog.Content class="sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title>Report situation</Dialog.Title>
			<Dialog.Description>
				Open a situation for something you have noticed, without waiting for an alert. It is raised as
				yours, its investigation starts, and it stays open until someone closes it.
			</Dialog.Description>
		</Dialog.Header>

		<form
			class="flex flex-col gap-3"
			onsubmit={(event) => {
				event.preventDefault();
				dialog.report();
			}}
		>
			{#if dialog.error}
				<ErrorAlert bind:error={dialog.error} />
			{/if}

			<fieldset disabled={dialog.reporting} class="flex min-w-0 flex-col gap-3">
				<Field.Field>
					<Field.Label for={`${idPrefix}-title`}>What is happening</Field.Label>
					<Input
						id={`${idPrefix}-title`}
						maxlength={REPORT_TITLE_MAX_LENGTH}
						placeholder="Checkout is timing out for some customers"
						bind:value={dialog.title}
					/>
				</Field.Field>

				<Field.Field>
					<Field.Label for={`${idPrefix}-description`}>Details</Field.Label>
					<Textarea
						id={`${idPrefix}-description`}
						rows={3}
						maxlength={REPORT_DESCRIPTION_MAX_LENGTH}
						placeholder="Optional"
						bind:value={dialog.description}
					/>
				</Field.Field>

				<Field.Field>
					<Field.Label for={`${idPrefix}-environment`}>Environment</Field.Label>
					<NativeSelect.Root
						id={`${idPrefix}-environment`}
						class="w-full"
						value={dialog.environmentId}
						onchange={(event) => dialog.pickEnvironment(event.currentTarget.value)}
					>
						<NativeSelect.Option value="">Choose an environment</NativeSelect.Option>
						{#each dialog.environments as environment (environment.id)}
							<NativeSelect.Option value={environment.id}>
								{environment.attributes.displayName}
							</NativeSelect.Option>
						{/each}
					</NativeSelect.Root>
				</Field.Field>

				<div class="flex flex-wrap gap-3">
					<Field.Field class="w-48">
						<Field.Label for={`${idPrefix}-service-search`}>Find service</Field.Label>
						<Input
							id={`${idPrefix}-service-search`}
							placeholder="Name"
							bind:value={dialog.serviceSearch}
						/>
					</Field.Field>
					<Field.Field class="min-w-48 flex-1">
						<Field.Label for={`${idPrefix}-service`}>Service</Field.Label>
						<NativeSelect.Root
							id={`${idPrefix}-service`}
							class="w-full"
							value={dialog.serviceId}
							onchange={(event) => dialog.pickService(event.currentTarget.value)}
						>
							<NativeSelect.Option value="">Not known</NativeSelect.Option>
							{#each dialog.serviceOptions as service (service.id)}
								<NativeSelect.Option value={service.id}>{service.name}</NativeSelect.Option>
							{/each}
						</NativeSelect.Root>
					</Field.Field>
				</div>
			</fieldset>

			<Dialog.Footer>
				<Dialog.Close>
					{#snippet child({ props })}
						<Button {...props} variant="outline" disabled={dialog.reporting}>Cancel</Button>
					{/snippet}
				</Dialog.Close>
				<Button type="submit" disabled={!dialog.canReport}>
					{#if dialog.reporting}
						<Spinner data-icon="inline-start" />
					{/if}
					Report
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
