<script lang="ts" module>
	import type { SelectOption } from "$components/forms/option-select/OptionSelect.svelte";

	export type FilterOption<V extends string> = SelectOption<V>;
</script>

<script lang="ts" generics="T extends string">
	import OptionSelect from "$components/forms/option-select/OptionSelect.svelte";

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
</script>

<OptionSelect {id} {label} {options} {value} {onchange} contentClass="min-w-48" />
