<script lang="ts">
	import SearchInput from "$components/forms/search-input/SearchInput.svelte";
	import FilterSelect from "$components/forms/filter-select/FilterSelect.svelte";
	import { situationStatusOptions, type SituationFilters } from "../../lib/filters";

	type Props = {
		filters: SituationFilters;
		onchange: (values: Partial<SituationFilters>) => void;
	};

	let { filters, onchange }: Props = $props();
</script>

<SearchInput value={filters.search} oninput={(search) => onchange({ search })} />
<FilterSelect
	id="situation-status-filter"
	label="Status"
	options={situationStatusOptions}
	value={filters.status}
	onchange={(status) => onchange({ status })}
/>
