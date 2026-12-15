import { Context, watch } from "runed";
import { page } from "$app/state";
import { listIncidentsOptions, getIncidentMetadataOptions } from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { ListFilters } from "$lib/list-filters.svelte";
import { incidentFilterSchema, incidentQueryFilters } from "$features/incidents/lib/filters";
import { createQuery } from "@tanstack/svelte-query";
import { useIncidentCreateDialog } from "$features/incidents/components/create-incident-dialog";

class IncidentsListViewController {
	private incidentDialog = useIncidentCreateDialog();
	private declareRequested = $derived(page.url.searchParams.get("declare") === "incident");
	/** Incidents can be declared only while incident management is on. */
	canDeclare = $derived(this.incidentDialog.enabled);

	constructor() {
		// ?declare=incident opens the declare dialog, empty, as the page's button does. The parameter is cleared
		// straight away, so going back doesn't reopen it.
		watch(
			() => this.declareRequested,
			(requested) => {
				if (!requested) {
					return;
				}
				if (this.incidentDialog.enabled) {
					this.incidentDialog.openCreate();
				}
				this.incidentDialog.clearDeclareParam();
			}
		);
	}

	filters = new ListFilters(incidentFilterSchema, { debounce: ["search"] });

	metadataQuery = createQuery(() => getIncidentMetadataOptions());
	paginatedIncidentsQuery = createPaginatedQuery({
		queryOptions: (pagination) =>
			listIncidentsOptions({
				query: { ...incidentQueryFilters(this.filters.committed), ...pagination },
			}),
	});

	query = $derived(this.paginatedIncidentsQuery.query);

	severityOptions = $derived([
		{ value: "", label: "All" },
		...(this.metadataQuery.data?.data.severities ?? [])
			.toSorted(
				(a, b) =>
					a.attributes.rank - b.attributes.rank ||
					a.attributes.name.localeCompare(b.attributes.name)
			)
			.map((severity) => ({
				value: severity.id,
				label: severity.attributes.name,
			})),
	]);
}

const ctx = new Context<IncidentsListViewController>("IncidentsListViewController");
export const initIncidentsListViewController = () => ctx.set(new IncidentsListViewController());
export const useIncidentsListViewController = () => ctx.get();
