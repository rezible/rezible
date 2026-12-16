<script lang="ts">
	import RiArrowDownSLine from "remixicon-svelte/icons/arrow-down-s-line";
	import { Button } from "$components/ui/button";
	import { Checkbox } from "$components/ui/checkbox";
	import * as Popover from "$components/ui/popover";
	import type { FilterOption } from "$components/forms/filter-select/FilterSelect.svelte";
	import { multiSelectSummary, toggleSelection } from "./selection";

	type Props = {
		/** Names the filter, such as "Kind"; shown above the dropdown. */
		label: string;
		/** Plural noun for the trigger text, such as "kinds". */
		noun: string;
		options: readonly FilterOption<string>[];
		/** Selected values; empty selects every option. */
		value: readonly string[];
		onchange: (value: string[]) => void;
		/** Trigger element id, for pages and journeys that address the filter directly. */
		id?: string;
	};

	const optionIdPrefix = $props.id();
	const { label, noun, options, value, onchange, id = `${optionIdPrefix}-trigger` }: Props = $props();

	const summary = $derived(multiSelectSummary(value, options, noun));

	const setChecked = (optionValue: string, checked: boolean) => {
		onchange(toggleSelection(value, options, optionValue, checked));
	};

	const clear = () => {
		onchange([]);
	};
</script>

<div class="flex min-w-0 flex-col gap-1.5">
	<label for={id} class="text-sm font-medium text-foreground">{label}</label>
	<Popover.Root>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button
					{...props}
					{id}
					variant="outline"
					class="w-full justify-between gap-1.5 bg-card pr-2 pl-2.5 font-normal"
					aria-label={`${label}: ${summary}`}
				>
					<span class="truncate">{summary}</span>
					<RiArrowDownSLine class="size-4 text-muted-foreground" aria-hidden="true" />
				</Button>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content align="start" class="w-64 gap-1 p-1">
			<div role="group" aria-label={label} class="flex max-h-80 flex-col overflow-y-auto">
				{#each options as option (option.value)}
					{@const optionId = `${optionIdPrefix}-${option.value}`}
					<label
						for={optionId}
						class="flex cursor-pointer items-center gap-2 rounded-sm px-2 py-1.5 hover:bg-accent hover:text-accent-foreground"
					>
						<Checkbox
							id={optionId}
							checked={value.includes(option.value)}
							onCheckedChange={(checked) => setChecked(option.value, checked)}
						/>
						<span class="min-w-0 flex-1 truncate">{option.label}</span>
					</label>
				{/each}
			</div>
			{#if value.length > 0}
				<div class="border-t pt-1">
					<Button variant="ghost" size="sm" class="w-full justify-start" onclick={clear}>
						Show all {noun}
					</Button>
				</div>
			{/if}
		</Popover.Content>
	</Popover.Root>
</div>
