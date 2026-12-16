<script lang="ts">
	import OptionSelect, { type SelectOption } from "$components/forms/option-select/OptionSelect.svelte";
	import { Input } from "$components/ui/input";
	import { Textarea } from "$components/ui/textarea";
	import * as Field from "$components/ui/field";
	import { getLocalTimeZone, parseDateTime, toCalendarDateTime, toZoned } from "@internationalized/date";
	import { useEventDialog } from "../controller.svelte";

	const editor = useEventDialog();
	const eventKindOptions = [
		{ value: "observation", label: "observation" },
		{ value: "action", label: "action" },
		{ value: "decision", label: "decision" },
		{ value: "context", label: "context" },
		{ value: "finding", label: "finding" },
		{ value: "recommendation", label: "recommendation" },
	] as const satisfies readonly SelectOption[];
</script>

<Field.Group>
	<Field.Field>
		<Field.Label for="analysis-entry-title">Title</Field.Label>
		<Input id="analysis-entry-title" bind:value={editor.title} required disabled={editor.loading} />
	</Field.Field>
	<Field.Field>
		<Field.Label for="analysis-entry-kind">Kind</Field.Label>
		<OptionSelect
			id="analysis-entry-kind"
			options={eventKindOptions}
			bind:value={editor.kind}
			disabled={editor.loading}
		/>
	</Field.Field>
	{#if editor.hasTimestamp}
		<Field.Field>
			<Field.Label for="analysis-entry-time">Time ({getLocalTimeZone()})</Field.Label>
			<Input
				id="analysis-entry-time"
				type="datetime-local"
				step="1"
				value={toCalendarDateTime(editor.timestamp).toString()}
				oninput={(event) => {
					if (event.currentTarget.value)
						editor.timestamp = toZoned(
							parseDateTime(event.currentTarget.value),
							getLocalTimeZone()
						);
				}}
				required
				disabled={editor.loading}
			/>
		</Field.Field>
	{/if}
	<Field.Field>
		<Field.Label for="analysis-entry-body">Description</Field.Label>
		<Textarea id="analysis-entry-body" bind:value={editor.body} rows={6} disabled={editor.loading} />
	</Field.Field>
</Field.Group>
