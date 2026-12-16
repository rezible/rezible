<script lang="ts">
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";
	import * as Field from "$components/ui/field";
	import { Spinner } from "$components/ui/spinner";
	import { Textarea } from "$components/ui/textarea";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import PaginatedQueryListBox from "$components/layout/paginated-query-listbox/PaginatedQueryListBox.svelte";
	import SituationInvestigationQuestionRow from "./SituationInvestigationQuestionRow.svelte";
	import { useSituationInvestigationController } from "./controller.svelte";

	const controller = useSituationInvestigationController();
</script>

<section aria-labelledby="follow-up-questions-title" class="flex flex-col gap-4">
	<SectionHeading id="follow-up-questions-title" title="Questions and answers" />

	{#if !controller.transcriptPruned}
		<form
			class="flex flex-col items-start gap-3"
			onsubmit={(event) => {
				event.preventDefault();
				void controller.submitQuestion();
			}}
		>
			<Field.FieldGroup>
				<Field.Field data-invalid={controller.questionValidationError}>
					<Field.FieldLabel for="investigation-follow-up-question">Ask a question</Field.FieldLabel>
					<Textarea
						id="investigation-follow-up-question"
						bind:value={controller.questionDraft}
						rows={4}
						disabled={controller.questionSubmitting || !!controller.run.budgetMessage}
						aria-invalid={controller.questionValidationError}
						oninput={(event) => controller.updateQuestionDraft(event.currentTarget.value)}
					/>
					<Field.FieldDescription>
						Ask about this situation. Answers use the investigation so far.
					</Field.FieldDescription>
					{#if controller.questionValidationError}
						<Field.FieldError>Enter a question before submitting.</Field.FieldError>
					{/if}
				</Field.Field>
			</Field.FieldGroup>

			<Button type="submit" disabled={controller.questionSubmitting || !!controller.run.budgetMessage}>
				{#if controller.questionSubmitting}
					<Spinner data-icon="inline-start" /> Submitting
				{:else}
					Ask
				{/if}
			</Button>
		</form>
	{/if}

	{#if controller.questionError}
		<Alert.Root variant="destructive">
			<Alert.Title>Question submission failed</Alert.Title>
			<Alert.Description>
				<p>{controller.questionError}</p>
				<p>
					Your draft is retained. Submit it again without changing the text to reuse the same
					submission key; changing the text starts a new submission.
				</p>
			</Alert.Description>
		</Alert.Root>
	{/if}

	{#if controller.questionSuccessMessage}
		<p role="status" class="rounded-md border bg-muted/40 px-3 py-2 text-sm">
			{controller.questionSuccessMessage}
		</p>
	{/if}

	{#if controller.questionInputsUnavailable}
		<p role="status" class="text-sm text-muted-foreground">Question history is unavailable.</p>
	{:else if controller.questionQuery.isPending && !controller.questionQuery.data}
		<p role="status" class="flex items-center gap-2 text-sm text-muted-foreground">
			<Spinner /> Loading questions
		</p>
	{:else if controller.questionQuery.isError && !controller.questionQuery.data}
		<div role="alert" class="flex flex-col items-start gap-3 text-sm">
			<p>Question history could not be loaded.</p>
			<Button variant="outline" size="sm" onclick={() => controller.questionQuery.refetch()}>
				Retry
			</Button>
		</div>
	{:else}
		{#if controller.questionQuery.isError}
			<div role="status" class="flex items-center justify-between gap-3 text-xs text-muted-foreground">
				<span>Refresh failed. Showing previously loaded questions.</span>
				<Button variant="ghost" size="sm" onclick={() => controller.questionQuery.refetch()}>
					Retry
				</Button>
			</div>
		{/if}

		<PaginatedQueryListBox {...controller.questionPage}>
			{#if controller.answerRows.length}
				<ol class="flex flex-col gap-3">
					{#each controller.answerRows as row (row.input.id)}
						<SituationInvestigationQuestionRow {row} />
					{/each}
				</ol>
			{:else}
				<p class="text-sm text-muted-foreground">No questions have been submitted.</p>
			{/if}
		</PaginatedQueryListBox>
	{/if}
</section>
