<script lang="ts">
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import OptionSelect from "$components/forms/option-select/OptionSelect.svelte";
	import * as Card from "$components/ui/card";
	import * as Field from "$components/ui/field";
	import { Button } from "$components/ui/button";
	import { Input } from "$components/ui/input";
	import { NativeSelect, NativeSelectOption } from "$components/ui/native-select";
	import { Textarea } from "$components/ui/textarea";
	import { cn } from "$lib/utils";
	import { detailSeverityOptions } from "./fixtures";

	let title = $state("Checkout API latency regression");
	let ownerEmail = $state("not-an-email");
	let environment = $state("");
	let severity = $state("sev2");
	let summary = $state("");
	let submittedMessage = $state<string | undefined>(undefined);

	const emailError = $derived(
		ownerEmail.trim() !== "" && !ownerEmail.includes("@")
			? "Enter a valid work email address."
			: undefined
	);
	const environmentError = $derived(environment === "" ? "Choose an affected environment." : undefined);
	const selectedSeverityLabel = $derived(
		detailSeverityOptions.find((opt) => opt.value === severity)?.label ?? "Choose severity"
	);

	const handleSubmit = (event: SubmitEvent) => {
		event.preventDefault();
		if (emailError || environmentError) {
			submittedMessage = "Fix the highlighted fields before declaring the incident.";
			return;
		}
		submittedMessage = `Ready to declare (${title}, ${environment}, ${selectedSeverityLabel}).`;
	};
</script>

<section id="template-form" aria-label="Form template" class="flex flex-col gap-4">
	<Card.Root class="w-full max-w-2xl">
		<Card.Header class="border-b pb-4">
			<Card.Title class="type-section">Declare incident</Card.Title>
			<Card.Description>Record customer impact and assign initial response details.</Card.Description>
		</Card.Header>
		<form onsubmit={handleSubmit} novalidate>
			<Card.Content class="flex flex-col gap-5 pb-6">
				<Field.Field>
					<Field.Label>Linked situation</Field.Label>
					<a
						href="#template-form-situation"
						onclick={(event) => event.preventDefault()}
						class="group flex items-center justify-between gap-3 rounded-md border bg-background/50 px-3 py-2 text-sm transition-colors hover:bg-muted/50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
					>
						<span class="min-w-0 truncate">
							<span class="mr-2 font-normal text-muted-foreground tabular-nums">SIT-412</span>
							<span class="font-medium text-foreground">Checkout API 5xx errors</span>
						</span>
						<RiArrowRightSLine
							class="size-4 shrink-0 text-muted-foreground/60 transition-colors group-hover:text-foreground"
							aria-hidden="true"
						/>
					</a>
				</Field.Field>

				<Field.Field>
					<Field.Label for="template-form-title">Title</Field.Label>
					<Input id="template-form-title" bind:value={title} />
					<Field.Description>Short summary of customer-facing impact.</Field.Description>
				</Field.Field>

				<Field.Field data-invalid={emailError ? "true" : undefined}>
					<Field.Label for="template-form-owner">Incident lead email</Field.Label>
					<Input
						id="template-form-owner"
						type="email"
						bind:value={ownerEmail}
						aria-invalid={emailError ? "true" : undefined}
						aria-describedby={emailError ? "template-form-owner-error" : undefined}
					/>
					{#if emailError}
						<Field.Error id="template-form-owner-error">{emailError}</Field.Error>
					{/if}
				</Field.Field>

				<div class="grid gap-4 sm:grid-cols-2">
					<Field.Field data-invalid={environmentError ? "true" : undefined}>
						<Field.Label for="template-form-env">Environment</Field.Label>
						<NativeSelect
							id="template-form-env"
							class={cn("w-full", environment === "" && "[&_select]:text-muted-foreground")}
							bind:value={environment}
							aria-invalid={environmentError ? "true" : undefined}
							aria-describedby={environmentError ? "template-form-env-error" : undefined}
						>
							<NativeSelectOption value="">Choose an environment…</NativeSelectOption>
							<NativeSelectOption value="prod-eu" class="text-foreground">
								production-eu-west-1
							</NativeSelectOption>
							<NativeSelectOption value="prod-us" class="text-foreground">
								production-us-east-1
							</NativeSelectOption>
							<NativeSelectOption value="legacy" disabled>
								legacy-eu-central (read-only)
							</NativeSelectOption>
						</NativeSelect>
						{#if environmentError}
							<Field.Error id="template-form-env-error">{environmentError}</Field.Error>
						{/if}
					</Field.Field>

					<Field.Field>
						<Field.Label for="template-form-severity">Severity</Field.Label>
						<OptionSelect
							id="template-form-severity"
							options={detailSeverityOptions}
							bind:value={severity}
						>
							{#snippet item(option)}
								{@const match = detailSeverityOptions.find((o) => o.value === option.value)}
								<span class="flex items-center gap-2">
									{#if match}
										<span
											class="size-2.5 shrink-0 rounded-full"
											style={`background-color: ${match.color}`}
											aria-hidden="true"
										></span>
									{/if}
									<span>{option.label}</span>
								</span>
							{/snippet}
						</OptionSelect>
					</Field.Field>
				</div>

				<Field.Field>
					<Field.Label for="template-form-summary">Initial notes</Field.Label>
					<Textarea
						id="template-form-summary"
						rows={4}
						bind:value={summary}
						placeholder="What changed, what customers see, and first mitigation steps…"
					/>
				</Field.Field>

				{#if submittedMessage}
					<p role="status" class="text-xs text-muted-foreground">{submittedMessage}</p>
				{/if}
			</Card.Content>

			<Card.Footer class="flex flex-wrap items-center justify-end gap-2 border-t pt-4">
				<Button
					type="button"
					variant="outline"
					onclick={() => {
						ownerEmail = "lead@rezible.example";
						environment = "prod-eu";
						submittedMessage = undefined;
					}}
				>
					Cancel
				</Button>
				<Button type="submit">Declare incident</Button>
			</Card.Footer>
		</form>
	</Card.Root>
</section>
