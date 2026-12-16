import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { getLocalTimeZone, now, parseDateTime, toCalendarDateTime, toZoned } from "@internationalized/date";
import { Context } from "runed";

import {
	type ApiError,
	listIncidentActionsOptions,
	listIncidentActionsQueryKey,
	listSystemAnalysisEntriesOptions,
	recordIncidentActionMutation,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import type { IncidentActionKind } from "$features/incidents/lib/actions";
import { responseHistory } from "$features/incidents/lib/history";
import { useIncidentView } from "../../controller.svelte";

// The API's largest page. Decisions past it are noted rather than paged.
const DECISIONS_PAGE_SIZE = 50;

const localNow = () => toCalendarDateTime(now(getLocalTimeZone())).toString().slice(0, 16);

const isoFromLocal = (time: string) => toZoned(parseDateTime(time), getLocalTimeZone()).toAbsoluteString();

type ActionDraft = {
	title: string;
	kind: IncidentActionKind;
	time: string;
	body: string;
	/** Made when the dialog opens, so resubmitting the same draft records the action once. */
	reference: string;
};

/** The incident's response history: its milestones, recorded actions and recorded decisions. */
class ResponseHistoryController {
	private view = useIncidentView();
	private queryClient = useQueryClient();

	private incidentId = $derived(this.view.incidentId);
	private systemAnalysisId = $derived(this.view.systemAnalysisId ?? "");

	actionsQuery = createQuery(() => ({
		...listIncidentActionsOptions({ path: { id: this.incidentId } }),
		enabled: !!this.incidentId,
	}));

	private decisionsPaginator = createPaginatedQuery({
		source: "local",
		queryOptions: (pagination) => ({
			...listSystemAnalysisEntriesOptions({
				path: { id: this.systemAnalysisId },
				query: { ...pagination, pageSize: DECISIONS_PAGE_SIZE, kind: ["decision"] },
			}),
			enabled: !!this.systemAnalysisId,
		}),
	});
	decisionsQuery = $derived(this.decisionsPaginator.query);

	private milestones = $derived(this.view.incident?.attributes.milestones ?? []);
	private actions = $derived(this.actionsQuery.data?.data ?? []);
	private decisions = $derived(this.decisionsQuery.data?.data ?? []);
	entries = $derived(responseHistory(this.milestones, this.actions, this.decisions));

	/** Decisions past the first page, which the analysis lists. */
	unlistedDecisions = $derived.by(() => {
		const total = this.decisionsQuery.data?.pagination.total ?? 0;
		return Math.max(0, total - this.decisions.length);
	});

	/** Actions and decisions load separately; the milestones arrive with the incident. */
	loading = $derived(
		this.actionsQuery.isPending || (!!this.systemAnalysisId && this.decisionsQuery.isPending)
	);
	failed = $derived(this.actionsQuery.isError || this.decisionsQuery.isError);

	retry = () => {
		if (this.actionsQuery.isError) {
			void this.actionsQuery.refetch();
		}
		if (this.decisionsQuery.isError) {
			void this.decisionsQuery.refetch();
		}
	};

	actionDraft = $state<ActionDraft | undefined>();
	actionError = $state<ApiError | undefined>();
	private recordMutation = createMutation(() => ({
		...recordIncidentActionMutation(),
		onSuccess: async () => {
			this.actionDraft = undefined;
			await this.queryClient.invalidateQueries({
				queryKey: listIncidentActionsQueryKey({ path: { id: this.incidentId } }),
			});
		},
		onError: (error) => {
			this.actionError = error;
		},
	}));
	recordPending = $derived(this.recordMutation.isPending);

	openActionDialog = () => {
		this.actionError = undefined;
		this.actionDraft = {
			title: "",
			kind: "manual",
			time: localNow(),
			body: "",
			reference: `web:${crypto.randomUUID()}`,
		};
	};

	closeActionDialog = () => {
		this.actionDraft = undefined;
	};

	submitAction = () => {
		const draft = this.actionDraft;
		if (!draft || !this.incidentId || this.recordPending) {
			return;
		}
		this.actionError = undefined;
		this.recordMutation.mutate({
			path: { id: this.incidentId },
			body: {
				attributes: {
					title: draft.title.trim(),
					kind: draft.kind,
					occurredAt: isoFromLocal(draft.time),
					body: draft.body.trim(),
					reference: draft.reference,
				},
			},
		});
	};
}

const ctx = new Context<ResponseHistoryController>("ResponseHistoryController");
export const initResponseHistoryController = () => ctx.set(new ResponseHistoryController());
export const useResponseHistoryController = () => ctx.get();
