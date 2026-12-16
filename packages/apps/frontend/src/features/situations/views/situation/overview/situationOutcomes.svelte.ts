import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { getLocalTimeZone, now, parseDateTime, toCalendarDateTime, toZoned } from "@internationalized/date";
import { toast } from "svelte-sonner";

import {
	type ApiError,
	errorDisplay,
	listSituationActionsOptions,
	listSituationOutcomesOptions,
	markSituationActionRemedialMutation,
	recordSituationActionMutation,
	setSituationOutcomeMutation,
} from "$lib/api";
import {
	type ActionKind,
	actionRows,
	canRecordActions,
	outcomePanel,
	type RecoveryVerdict,
} from "$features/situations/lib/outcomes";
import { situationPolling } from "$features/situations/lib/queries";
import { useSituationController } from "../controller.svelte";

const localNow = () => toCalendarDateTime(now(getLocalTimeZone())).toString().slice(0, 16);

const isoFromLocal = (time: string) => toZoned(parseDateTime(time), getLocalTimeZone()).toAbsoluteString();

type ActionDraft = {
	title: string;
	kind: ActionKind;
	time: string;
	body: string;
	remedial: boolean;
	/** Made when the dialog opens, so resubmitting the same draft records the action once. */
	reference: string;
};

type OutcomeDraft = {
	verdict: RecoveryVerdict;
	summary: string;
};

/** The situation's recorded actions and its recovery, and recording either. */
export class SituationOutcomesController {
	private page = useSituationController();
	private queryClient = useQueryClient();

	private situation = $derived(this.page.situation);
	private situationId = $derived(this.situation?.id ?? "");

	actionsQuery = createQuery(() => ({
		...listSituationActionsOptions({ path: { id: this.situationId } }),
		enabled: !!this.situationId,
		// Captures and verifications land asynchronously, on the page's cadence.
		...situationPolling,
	}));

	outcomesQuery = createQuery(() => ({
		...listSituationOutcomesOptions({ path: { id: this.situationId } }),
		enabled: !!this.situationId,
		// Captures and verifications land asynchronously, on the page's cadence.
		...situationPolling,
	}));

	private actions = $derived(this.actionsQuery.data?.data ?? []);
	private outcomes = $derived(this.outcomesQuery.data);

	canRecord = $derived(this.getCanRecord());
	actionRows = $derived(actionRows(this.actions, this.canRecord));
	panel = $derived(this.getPanel());
	// Each list needs both queries, so a missing one blocks the section; a failed refresh keeps both shown.
	loading = $derived(
		(this.actionsQuery.isPending && !this.actionsQuery.data) ||
			(this.outcomesQuery.isPending && !this.outcomesQuery.data)
	);
	loadFailed = $derived(
		(this.actionsQuery.isError && !this.actionsQuery.data) ||
			(this.outcomesQuery.isError && !this.outcomesQuery.data)
	);
	refreshFailed = $derived(!this.loadFailed && (this.actionsQuery.isError || this.outcomesQuery.isError));

	actionDraft = $state<ActionDraft | undefined>();
	actionError = $state<ApiError | undefined>();

	outcomeDraft = $state<OutcomeDraft | undefined>();
	outcomeError = $state<ApiError | undefined>();

	recordMutation = createMutation(() => ({
		...recordSituationActionMutation(),
		onSuccess: async () => {
			this.actionDraft = undefined;
			await this.refresh();
		},
		onError: (error) => {
			this.actionError = error;
		},
	}));
	recordPending = $derived(this.recordMutation.isPending);

	markMutation = createMutation(() => ({
		...markSituationActionRemedialMutation(),
		onSuccess: () => this.refresh(),
		onError: (error) => {
			const display = errorDisplay(error);
			toast.error(display.title, { description: display.detail });
		},
	}));
	markPending = $derived(this.markMutation.isPending);

	stateMutation = createMutation(() => ({
		...setSituationOutcomeMutation(),
		onSuccess: async () => {
			this.outcomeDraft = undefined;
			await this.refresh();
		},
		onError: (error) => {
			this.outcomeError = error;
		},
	}));
	statePending = $derived(this.stateMutation.isPending);

	retry = () => {
		this.actionsQuery.refetch();
		this.outcomesQuery.refetch();
	};

	openActionDialog = () => {
		this.actionError = undefined;
		this.actionDraft = {
			title: "",
			kind: "manual",
			time: localNow(),
			body: "",
			remedial: false,
			reference: `web:${crypto.randomUUID()}`,
		};
	};

	closeActionDialog = () => {
		this.actionDraft = undefined;
	};

	submitAction = () => {
		const draft = this.actionDraft;
		if (!draft || !this.situationId || this.recordPending) {
			return;
		}

		this.actionError = undefined;
		this.recordMutation.mutate({
			path: { id: this.situationId },
			body: {
				attributes: {
					title: draft.title.trim(),
					kind: draft.kind,
					occurredAt: isoFromLocal(draft.time),
					body: draft.body.trim(),
					remedial: draft.remedial,
					reference: draft.reference,
				},
			},
		});
	};

	markRemedial = (actionId: string) => {
		if (!this.situationId || this.markPending) {
			return;
		}
		this.markMutation.mutate({ path: { id: this.situationId, actionId } });
	};

	openOutcomeDialog = () => {
		this.outcomeError = undefined;
		this.outcomeDraft = {
			verdict: this.panel.statedVerdict ?? "recovered",
			summary: this.panel.statedSummary ?? "",
		};
	};

	closeOutcomeDialog = () => {
		this.outcomeDraft = undefined;
	};

	submitOutcome = () => {
		const draft = this.outcomeDraft;
		if (!draft || !this.situationId || this.statePending) {
			return;
		}

		this.outcomeError = undefined;
		this.stateMutation.mutate({
			path: { id: this.situationId },
			body: { attributes: { recoveryVerdict: draft.verdict, summary: draft.summary.trim() } },
		});
	};

	private getCanRecord() {
		const situation = this.situation;
		if (!situation) {
			return false;
		}
		return canRecordActions(situation.attributes);
	}

	private getPanel() {
		const situation = this.situation;
		if (!situation) {
			return { rows: [], canState: false };
		}
		return outcomePanel(situation.attributes, this.outcomes);
	}

	private async refresh() {
		const path = { id: this.situationId };
		await Promise.all([
			this.queryClient.invalidateQueries({ queryKey: listSituationActionsOptions({ path }).queryKey }),
			this.queryClient.invalidateQueries({ queryKey: listSituationOutcomesOptions({ path }).queryKey }),
		]);
	}
}
