<script lang="ts">
	import SearchInput from "$components/forms/search-input/SearchInput.svelte";
	import FilterSelect, { type FilterOption } from "$components/forms/filter-select/FilterSelect.svelte";
	import { incidentStatusOptions, type IncidentFilters } from "../../lib/filters";

	type Props = {
		filters: IncidentFilters;
		onchange: (values: Partial<IncidentFilters>) => void;
		severityOptions: FilterOption<string>[];
	};

	let { filters, onchange, severityOptions }: Props = $props();
</script>

<SearchInput value={filters.search} oninput={(search) => onchange({ search })} />
<FilterSelect
	id="incident-status-filter"
	label="Status"
	options={incidentStatusOptions}
	value={filters.status}
	onchange={(status) => onchange({ status })}
/>
<FilterSelect
	id="incident-severity-filter"
	label="Severity"
	options={severityOptions}
	value={filters.severityId}
	onchange={(severityId) => onchange({ severityId })}
/>
