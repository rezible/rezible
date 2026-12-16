import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context } from "runed";

import {
	confirmRetrospectiveTakeawayMutation,
	getRetrospectiveDraftOptions,
	getRetrospectiveDraftQueryKey,
	type ApiError,
} from "$lib/api";
import { draftBlockHtml, draftRows, type DraftBlockRow } from "$features/incidents/lib/draft";

import { useIncidentView } from "../../controller.svelte";

// How often an open review rereads its draft, so evidence that lands while it is written appears.
const DRAFT_REFRESH_INTERVAL_MS = 30_000;
import { useIncidentReportController } from "../controller.svelte";

/** The review draft Rezible assembled from the incident's evidence, beside the report. */
export class ReviewDraftController {
	private view = useIncidentView();
	private report = useIncidentReportController();
	private queryClient = useQueryClient();

	private retrospectiveId = $derived(this.view.retrospectiveId ?? "");

	draftQuery = createQuery(() => ({
		...getRetrospectiveDraftOptions({ path: { id: this.retrospectiveId } }),
		enabled: !!this.retrospectiveId,
		// The draft is composed from the evidence on each read; polling shows evidence that lands until the review closes.
		refetchInterval: this.view.reviewClosed ? false : DRAFT_REFRESH_INTERVAL_MS,
		refetchIntervalInBackground: false,
	}));
	private draft = $derived(this.draftQuery.data?.data.attributes);

	// The review is known closed before the draft is read again.
	frozen = $derived(this.view.reviewClosed || (this.draft?.frozen ?? false));
	rows = $derived(this.draft ? draftRows(this.draft, this.report.sections, this.frozen) : []);

	confirmError = $state<ApiError>();
	private confirmMut = createMutation(() => ({
		...confirmRetrospectiveTakeawayMutation(),
		onSuccess: async () => {
			this.confirmError = undefined;
			await this.queryClient.invalidateQueries({
				queryKey: getRetrospectiveDraftQueryKey({ path: { id: this.retrospectiveId } }),
			});
		},
		onError: (error) => {
			this.confirmError = error as ApiError;
		},
	}));
	confirmPending = $derived(this.confirmMut.isPending);

	canInsert = (row: DraftBlockRow) => {
		return this.report.canInsert && this.report.hasSection(row.section);
	};

	insert = (row: DraftBlockRow) => {
		this.report.insertIntoSection(row.section, draftBlockHtml(row));
	};

	confirm = (row: DraftBlockRow) => {
		const takeaway = row.takeaway;
		if (!takeaway || !this.retrospectiveId) {
			return;
		}
		this.confirmMut.mutate({
			path: { id: this.retrospectiveId },
			body: { attributes: { learningId: takeaway.learningId, body: takeaway.body } },
		});
	};
}

const ctx = new Context<ReviewDraftController>("ReviewDraftController");
export const initReviewDraftController = () => ctx.set(new ReviewDraftController());
