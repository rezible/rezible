import { closedReviewLine } from "$features/incidents/lib/review";
import {
	getDocumentSessionOptions,
	getIncidentOptions,
	getIncidentQueryKey,
	getRetrospectiveOptions,
	type GetIncidentResponse,
} from "$lib/api";
import { getLocalTimeZone } from "@internationalized/date";
import { createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context, watch, type Getter } from "runed";
import { page } from "$app/state";
import { goto } from "$app/navigation";
import { resolve } from "$app/paths";
import { referenceUrl } from "$lib/reference-url";
import { toast } from "svelte-sonner";
import { convertIncidentViewParam } from "$src/params/incidentView";

export class IncidentViewController {
	private queryClient = useQueryClient();

	/** The URL value: the incident's reference, or another value the API resolves, such as its UUID. */
	ref = $derived.by(() => this.refFn());
	// Queries read their options while the class initialises, before the constructor assigns the getter.
	private refFn = $state.raw<Getter<string>>(() => "");

	constructor(refFn: Getter<string>) {
		this.refFn = refFn;
		watch(
			() => [this.incidentQuery.data, this.activeView] as const,
			([response]) => {
				if (response) {
					this.useCanonicalUrl(response);
				}
			}
		);
	}

	incidentQuery = createQuery(() => ({
		...getIncidentOptions({ path: { id: this.ref } }),
		enabled: !!this.ref,
	}));
	incident = $derived(this.incidentQuery.data?.data);
	incidentId = $derived(this.incident?.id ?? "");
	reference = $derived(this.incident?.attributes.reference);

	/**
	 * Replaces a URL that names the incident another way with its reference URL, caching the response first, and
	 * one that names the analysis or report of an incident without a retrospective with its overview.
	 */
	private useCanonicalUrl(response: GetIncidentResponse) {
		const reference = response.data.attributes.reference;
		const viewUnavailable = this.activeView !== undefined && !response.data.attributes.retrospective;
		if (reference === this.ref && !viewUnavailable) {
			return;
		}
		if (reference !== this.ref) {
			this.queryClient.setQueryData(getIncidentQueryKey({ path: { id: reference } }), response);
		}
		let url = referenceUrl(page.url, this.ref, reference);
		if (viewUnavailable) {
			const overviewPath = resolve("/incidents/[ref]/[[view=incidentView]]", { ref: reference });
			url = `${overviewPath}${page.url.search}${page.url.hash}`;
		}
		void goto(url, {
			replaceState: true,
			noScroll: true,
			keepFocus: true,
		});
	}

	activeView = $derived(convertIncidentViewParam(page.params.view));

	/** The analysis and report exist only once a retrospective is attached. */
	hasRetrospective = $derived(!!this.incident?.attributes.retrospective);
	/** The view shown: the URL's, unless it names a retrospective view the incident does not have. */
	shownView = $derived(this.hasRetrospective ? this.activeView : undefined);

	timezone = $derived(getLocalTimeZone());

	incidentRetrospectiveId = $derived(this.incident?.attributes.retrospective?.id ?? "");
	retrospectiveQuery = createQuery(() => ({
		...getRetrospectiveOptions({ path: { id: this.incidentRetrospectiveId } }),
		enabled: !!this.incidentRetrospectiveId,
	}));
	retrospective = $derived(this.retrospectiveQuery.data?.data);
	retrospectiveId = $derived(this.retrospective?.id);

	retrospectiveDocumentId = $derived(this.retrospective?.attributes.documentId);
	retrospectiveDocumentSessionQuery = createQuery(() => ({
		...getDocumentSessionOptions({ path: { id: this.retrospectiveDocumentId ?? "" } }),
		enabled: !!this.retrospectiveDocumentId,
	}));
	retrospectiveDocument = $derived(this.retrospectiveDocumentSessionQuery.data?.data);

	reviewClosed = $derived(this.retrospective?.attributes.state === "closed");
	closedReviewLine = $derived(closedReviewLine(this.retrospective?.attributes));
	documentAccess = $derived(this.closedDocumentAccess());
	// A closed review freezes the analysis until the incident reopens; the report stays frozen.
	analysisFrozen = $derived(this.reviewClosed && this.incident?.attributes.responseState === "resolved");
	// Analysis writes need only a member and an unfrozen analysis, and a closed review's document session no longer
	// says who may edit, so a reopened incident's analysis is editable by whoever can view the review.
	analysisCanEdit = $derived.by(() => {
		const access = this.retrospectiveDocument?.access;
		if (!access || this.analysisFrozen) {
			return false;
		}
		return this.reviewClosed ? access.canView : access.canEdit;
	});

	refetchRetrospective = () => {
		void this.retrospectiveQuery.refetch();
	};

	private closedDocumentAccess() {
		const access = this.retrospectiveDocument?.access;
		if (!access || !this.reviewClosed) {
			return access;
		}
		return { ...access, canEdit: false, canManage: false };
	}

	systemAnalysisId = $derived(this.incident?.attributes.systemAnalysisId);

	share = async () => {
		try {
			await navigator.clipboard.writeText(page.url.href);
			toast.success("Incident link copied");
		} catch {
			toast.error("Unable to copy the incident link");
		}
	};
}

const ctx = new Context<IncidentViewController>("IncidentViewController");
export const initIncidentViewController = (refFn: Getter<string>) =>
	ctx.set(new IncidentViewController(refFn));
export const useIncidentView = () => ctx.get();
