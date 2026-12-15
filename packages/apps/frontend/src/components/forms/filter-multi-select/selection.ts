import type { FilterOption } from "$components/forms/filter-select/FilterSelect.svelte";

/**
 * The multi-select trigger text: "All kinds" with nothing selected, the option's label for one, otherwise the
 * count, such as "3 kinds". `noun` is the plural, such as "kinds".
 */
export function multiSelectSummary(
	selected: readonly string[],
	options: readonly FilterOption<string>[],
	noun: string
): string {
	if (selected.length === 0) {
		return `All ${noun}`;
	}
	if (selected.length === 1) {
		const option = options.find((candidate) => candidate.value === selected[0]);
		return option?.label ?? selected[0];
	}
	return `${selected.length} ${noun}`;
}

/** The selection after checking or unchecking one value, in the options' order. */
export function toggleSelection(
	selected: readonly string[],
	options: readonly FilterOption<string>[],
	value: string,
	checked: boolean
): string[] {
	const next = new Set(selected);
	if (checked) {
		next.add(value);
	} else {
		next.delete(value);
	}
	return options.map((option) => option.value).filter((candidate) => next.has(candidate));
}
