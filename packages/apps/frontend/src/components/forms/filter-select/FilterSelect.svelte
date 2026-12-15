<script lang="ts" module>
	export type FilterOption<V extends string> = {
		value: V;
		label: string;
	};
</script>

<script lang="ts" generics="T extends string">
	import * as Select from "$components/ui/select";

	type Props = {
		/** Names the filter; shown above the dropdown. */
		label: string;
		options: readonly FilterOption<T>[];
		value: T;
		onchange: (value: T) => void;
		/** Trigger element id, for pages and journeys that address the filter directly. */
		id?: string;
	};

	const generatedId = $props.id();
	const { label, options, value, onchange, id = `${generatedId}-filter` }: Props = $props();

	const selectedLabel = $derived(options.find((option) => option.value === value)?.label ?? "");

	const select = (next: string) => {
		const option = options.find((candidate) => candidate.value === next);
		if (option) {
			onchange(option.value);
		}
	};
</script>

<div class="flex min-w-0 flex-col gap-1.5">
	<label for={id} class="region-label">{label}</label>
	<Select.Root type="single" {value} onValueChange={select}>
		<!-- An "All" option may use the empty value; it is a choice, not a placeholder. -->
		<Select.Trigger
			{id}
			aria-label={`${label}: ${selectedLabel}`}
			class="w-full data-placeholder:text-foreground"
		>
			<span class="truncate">{selectedLabel}</span>
		</Select.Trigger>
		<Select.Content align="start" class="min-w-48">
			{#each options as option (option.value)}
				<Select.Item value={option.value} label={option.label}>
					<span class="truncate">{option.label}</span>
				</Select.Item>
			{/each}
		</Select.Content>
	</Select.Root>
</div>
