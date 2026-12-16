import { SvelteSet } from "svelte/reactivity";
import { Context, watch, type Getter } from "runed";
import { createQueries, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { goto } from "$app/navigation";
import { page } from "$app/state";
import {
	getIncidentOptions,
	type Incident,
	getSituationOptions,
	getSituationQueryKey,
	listSituationsQueryKey,
	type GetSituationResponse,
	type Situation,
} from "$lib/api";
import { isDefinitiveUnavailableError } from "$features/situations/lib/model";
import { retryUnlessUnavailable, situationPolling } from "$features/situations/lib/queries";
import { situationHref } from "$features/situations/lib/routes";
import { referenceUrl } from "$lib/reference-url";
import { timeDisplay } from "$lib/time-display.svelte";
import { activeHoldUntil, longRunningStatus, mergedIntoLink } from "$features/situations/lib/status";
import {
	declareSituationFrom,
	useIncidentCreateDialog,
} from "$features/incidents/components/create-incident-dialog";

/** Loads the situation at its reference URL, with its linked incidents, and declares incidents from it. */
export class SituationController {
	private queryClient = useQueryClient();
	private incidentDialog = useIncidentCreateDialog();

	/** The URL value: the situation's reference, or another value the API resolves, such as its UUID. */
	ref = $derived.by(() => this.refFn());
	// Queries read their options while the class initialises, before the constructor assigns the getter.
	private refFn = $state.raw<Getter<string>>(() => "");

	constructor(refFn: Getter<string>) {
		this.refFn = refFn;

		watch(
			() => this.situationQuery.data,
			(response) => {
				if (response) {
					this.useReferenceUrl(response);
				}
			}
		);
		// ?declare=incident, the target of the notice's button, opens the declare dialog for this situation once
		// it has loaded at its reference URL, so switching the address doesn't bring the parameter back. The
		// parameter is cleared straight away, so going back or a refetch doesn't reopen it.
		watch(
			() => [this.declareRequested, this.reference === this.ref] as const,
			([requested, atReferenceUrl]) => {
				if (!requested || !atReferenceUrl) {
					return;
				}
				if (this.canDeclareIncident) {
					this.declareIncident();
				}
				this.incidentDialog.clearDeclareParam();
			}
		);
		// Each fetch rechecks the hold against wall time, and a timer moves past it when the deadline passes, so
		// Release turns back into Keep open without waiting for a refetch. A changed hold cancels the timer.
		watch(
			() => [this.situation?.attributes.holdUntil, this.situationQuery.dataUpdatedAt] as const,
			([holdUntil]) => {
				this.holdCheckedAt = Date.now();
				const remaining = Date.parse(holdUntil ?? "") - this.holdCheckedAt;
				if (!(remaining > 0)) {
					return;
				}
				const timer = setTimeout(() => {
					this.holdCheckedAt = Date.now();
				}, remaining + 1);
				return () => clearTimeout(timer);
			}
		);
	}

	situationQuery = createQuery(() => ({
		...getSituationOptions({ path: { id: this.ref } }),
		...situationPolling,
		enabled: !!this.ref,
		retry: retryUnlessUnavailable,
	}));

	situationUnavailable = $derived(isDefinitiveUnavailableError(this.situationQuery.error));
	situation = $derived(this.situationUnavailable ? undefined : this.situationQuery.data?.data);
	/** The loaded situation's UUID, which every other request uses. */
	situationId = $derived(this.situation?.id);
	/** A situation merges only into one in its environment. */
	situationEnvironmentId = $derived(this.situation?.attributes.environment.id);
	reference = $derived(this.situation?.attributes.reference);
	stage = $derived(this.situation?.attributes.stage);
	/** The value links to this situation use: its reference once loaded, until then the URL value. */
	linkRef = $derived(this.reference ?? this.ref);
	/** The situation this one was merged into, shown as a banner linking to it. */
	mergedInto = $derived(this.situation ? mergedIntoLink(this.situation.attributes) : undefined);
	mergedIntoHref = $derived(this.mergedInto ? situationHref(this.mergedInto.ref) : undefined);
	isInvestigationView = $derived(page.params.view === "investigation");

	investigationId = $derived(this.situation?.attributes.investigationId);
	investigationHref = $derived(situationHref(this.linkRef, "investigation", page.url.search));

	/** When the hold deadline was last checked against wall time; never used for detection. */
	private holdCheckedAt = $state(Date.now());
	holdUntil = $derived(
		this.situation ? activeHoldUntil(this.situation.attributes, this.holdCheckedAt) : undefined
	);
	longRunning = $derived(
		this.situation ? longRunningStatus(this.situation.attributes, timeDisplay.now) : undefined
	);

	incidentIds = $derived([
		...new SvelteSet(this.situation?.attributes.linkedIncidents.map((incident) => incident.id) ?? []),
	]);
	incidentsQuery = createQueries(() => ({
		queries: this.incidentIds.map((id) => getIncidentOptions({ path: { id } })),
	}));

	/** Loaded linked incidents in the situation's order; loading or failed ones are omitted. */
	linkedIncidents = $derived(this.getLinkedIncidents());
	linkedIncidentsLoading = $derived(this.incidentsQuery.some((query) => query.isPending && !query.data));
	/** Read from the summary's linked incidents, so it is known before the incident queries load. */
	hasUnresolvedIncident = $derived(
		!!this.situation?.attributes.linkedIncidents.some((incident) => !incident.resolved)
	);
	/** The incident the situation was reported for, when it was declared without one. */
	declaredIncidentId = $derived(this.situation?.attributes.declaredIncidentId);

	private declareRequested = $derived(page.url.searchParams.get("declare") === "incident");
	/** Open and closed situations can both start an incident. */
	canDeclareIncident = $derived(this.incidentDialog.enabled);

	private declareIncident() {
		if (!this.situation) {
			return;
		}
		this.incidentDialog.openCreate({ situation: declareSituationFrom(this.situation) });
	}

	/** Stores the returned situation under this page's key, then refreshes every list and the Watching count. */
	applySituation = async (situation: Situation) => {
		const queryKey = getSituationQueryKey({ path: { id: this.ref } });
		this.queryClient.setQueryData(queryKey, { data: situation });
		await this.queryClient.invalidateQueries({ queryKey: listSituationsQueryKey() });
	};

	/** Replaces a URL that names the situation another way with its reference URL, caching the response first. */
	private useReferenceUrl(response: GetSituationResponse) {
		const reference = response.data.attributes.reference;
		if (reference === this.ref) {
			return;
		}
		this.queryClient.setQueryData(getSituationQueryKey({ path: { id: reference } }), response);
		void goto(referenceUrl(page.url, this.ref, reference), {
			replaceState: true,
			noScroll: true,
			keepFocus: true,
		});
	}

	private getLinkedIncidents() {
		const incidents: Incident[] = [];
		for (const query of this.incidentsQuery) {
			const incident = query.data?.data;
			if (incident) {
				incidents.push(incident);
			}
		}
		return incidents;
	}
}

const ctx = new Context<SituationController>("SituationController");
export const initSituationController = (refFn: Getter<string>) => ctx.set(new SituationController(refFn));
export const useSituationController = () => ctx.get();
