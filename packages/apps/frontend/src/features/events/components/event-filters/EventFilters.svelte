<script lang="ts">
	import FilterMultiSelect from "$components/forms/filter-multi-select/FilterMultiSelect.svelte";
	import FilterSelect, { type FilterOption } from "$components/forms/filter-select/FilterSelect.svelte";
	import { eventKindLabel, eventKinds } from "$features/events/lib/presentation";
	import { eventTimeOptions, type EventFilters } from "../../lib/filters";

	type Props = {
		filters: EventFilters;
		onchange: (values: Partial<EventFilters>) => void;
	};

	let { filters, onchange }: Props = $props();

	const kindOptions: FilterOption<string>[] = eventKinds.map((kind) => ({
		value: kind,
		label: eventKindLabel(kind),
	}));

	const selectedKinds = $derived(filters.kind ? filters.kind.split(",") : []);

	const setKinds = (kinds: string[]) => {
		onchange({ kind: kinds.join(",") });
	};
</script>

<FilterMultiSelect
	id="event-kind-filter"
	label="Kind"
	noun="kinds"
	options={kindOptions}
	value={selectedKinds}
	onchange={setKinds}
/>
<FilterSelect
	id="event-time-filter"
	label="Occurred"
	options={eventTimeOptions}
	value={filters.time}
	onchange={(time) => onchange({ time })}
/>
