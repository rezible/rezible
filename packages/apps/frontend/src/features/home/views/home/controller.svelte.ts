import { Context } from "runed";
import { createQuery } from "@tanstack/svelte-query";
import {
	type SituationSummary,
	listInboxItemsOptions,
	listIncidentsOptions,
	listSituationsOptions,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { createInvestigationConclusions } from "$features/situations/lib/conclusions.svelte";
import { situationStatusOption } from "$features/situations/lib/filters";
import { inboxRow, type HomeInboxRow } from "./model";

const PREVIEW_PAGE_SIZE = 5;

class HomeController {
	inboxQuery = createQuery(() => listInboxItemsOptions());
	inboxMore = $derived(this.inboxQuery.data?.more ?? false);

	private incidentsPage = createPaginatedQuery({
		source: "local",
		queryOptions: () =>
			listIncidentsOptions({
				query: { page: 1, pageSize: PREVIEW_PAGE_SIZE, resolved: false },
			}),
	});
	incidentsQuery = $derived(this.incidentsPage.query);

	private situationsPage = createPaginatedQuery({
		source: "local",
		queryOptions: () =>
			listSituationsOptions({
				query: { ...situationStatusOption("raised").query, page: 1, pageSize: PREVIEW_PAGE_SIZE },
			}),
	});
	situationsQuery = $derived(this.situationsPage.query);

	situations = $derived(this.situationsQuery.data?.data ?? []);
	private conclusions = createInvestigationConclusions(() =>
		this.situations.map((situation) => situation.attributes.investigationId)
	);

	inboxRows = $derived(this.buildInboxRows());
	incidents = $derived(this.incidentsQuery.data?.data ?? []);

	// No number until a response arrives; counts the rows shown, not the items they were built from.
	inboxCount = $derived(this.inboxQuery.data ? this.inboxRows.length : undefined);
	incidentsTotal = $derived(this.incidentsQuery.data?.pagination.total);
	situationsTotal = $derived(this.situationsQuery.data?.pagination.total);

	conclusionFor(situation: SituationSummary) {
		return this.conclusions.conclusionFor(situation.attributes.investigationId);
	}

	private buildInboxRows() {
		const rows: HomeInboxRow[] = [];
		for (const item of this.inboxQuery.data?.data ?? []) {
			const row = inboxRow(item);
			if (row) {
				rows.push(row);
			}
		}
		return rows;
	}
}

const ctx = new Context<HomeController>("HomeController");
export const initHomeController = () => ctx.set(new HomeController());
export const useHomeController = () => ctx.get();
