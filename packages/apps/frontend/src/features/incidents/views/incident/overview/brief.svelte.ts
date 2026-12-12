import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { getLocalTimeZone, now, parseDateTime, toCalendarDateTime, toZoned } from "@internationalized/date";
import { toast } from "svelte-sonner";

import {
	type ApiError,
	errorDisplay,
	getWatchOptions,
	getIncidentBriefOptions,
	getIncidentBriefQueryKey,
	listChangeProposalsOptions,
	recordIncidentActionMutation,
	removeIncidentChangeMutation,
	setIncidentChangeMutation,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { type ActionKind, actionRows } from "$features/situations/lib/outcomes";
import { SITUATION_POLL_INTERVAL_MS } from "$features/situations/lib/model";
import {
	changeRows,
	deploymentCandidates,
	type IncidentChangeRole,
	learningRows,
	pullRequestRows,
	recoveryRows,
	watchRows,
} from "$features/incidents/lib/brief";
import { useIncidentView } from "../controller.svelte";

const localNow = () => toCalendarDateTime(now(getLocalTimeZone())).toString().slice(0, 16);

const isoFromLocal = (time: string) => toZoned(parseDateTime(time), getLocalTimeZone()).toAbsoluteString();

type ActionDraft = {
	title: string;
	kind: ActionKind;
	time: string;
	body: string;
	/** Made when the dialog opens, so resubmitting the same draft records the action once. */
	reference: string;
};

/** The incident's live resolution brief, its change links and its recorded actions. */
export class IncidentBriefController {
	private view = useIncidentView();
	private queryClient = useQueryClient();

	private incidentId = $derived(this.view.incidentId);

	briefQuery = createQuery(() => ({
		...getIncidentBriefOptions({ path: { id: this.incidentId } }),
		enabled: !!this.incidentId,
		// Investigations, captures and verifications land asynchronously, on the situation page's cadence.
		refetchInterval: SITUATION_POLL_INTERVAL_MS,
		refetchIntervalInBackground: false,
	}));
	private brief = $derived(this.briefQuery.data?.data);

	nextChecks = $derived(this.brief?.nextChecks ?? []);
	changes = $derived(this.brief ? changeRows(this.brief) : []);
	deploymentCandidates = $derived(this.brief ? deploymentCandidates(this.brief) : []);
	recovery = $derived(this.brief ? recoveryRows(this.brief) : []);
	learnings = $derived(this.brief ? learningRows(this.brief) : []);
	learningsCut = $derived(this.brief?.learningsCut ?? false);
	watches = $derived(this.brief ? watchRows(this.brief) : []);
	pullRequests = $derived(this.brief ? pullRequestRows(this.brief) : []);

	// The watch opened for its check results and metrics, read from the watch itself.
	openWatchId = $state<string>();
	private watchQuery = createQuery(() => ({
		...getWatchOptions({ path: { id: this.openWatchId ?? "" } }),
		enabled: this.openWatchId !== undefined,
	}));
	openWatch = $derived(this.watchQuery.data?.data);
	openWatchLoading = $derived(this.openWatchId !== undefined && this.watchQuery.isPending);
	openWatchFailed = $derived(this.watchQuery.isError);

	toggleWatch = (watchId: string) => {
		this.openWatchId = this.openWatchId === watchId ? undefined : watchId;
	};
	actions = $derived(actionRows(this.brief?.actions ?? [], false));

	// Open proposals, to link one as the planned fix.
	planningFix = $state(false);
	private proposalsPaginator = createPaginatedQuery({
		source: "local",
		queryOptions: (pagination) => ({
			...listChangeProposalsOptions({ query: { ...pagination, state: "open", pageSize: 50 } }),
			enabled: this.planningFix,
		}),
	});
	private proposalsQuery = $derived(this.proposalsPaginator.query);
	proposals = $derived(
		(this.proposalsQuery.data?.data ?? []).filter(
			(proposal) =>
				!this.brief?.changes.some((change) => change.attributes.proposal?.id === proposal.id)
		)
	);
	proposalsLoading = $derived(this.proposalsQuery.isPending);

	private setChangeMutation = createMutation(() => ({
		...setIncidentChangeMutation(),
		onSuccess: () => this.refresh(),
		onError: (error) => this.toastError(error),
	}));
	private removeChangeMutation = createMutation(() => ({
		...removeIncidentChangeMutation(),
		onSuccess: () => this.refresh(),
		onError: (error) => this.toastError(error),
	}));
	changePending = $derived(this.setChangeMutation.isPending || this.removeChangeMutation.isPending);

	actionDraft = $state<ActionDraft | undefined>();
	actionError = $state<ApiError | undefined>();
	private recordMutation = createMutation(() => ({
		...recordIncidentActionMutation(),
		onSuccess: async () => {
			this.actionDraft = undefined;
			await this.refresh();
		},
		onError: (error) => {
			this.actionError = error;
		},
	}));
	recordPending = $derived(this.recordMutation.isPending);

	linkDeployment = (changePointId: string) => {
		this.setChange({ runtimeChangeId: changePointId, role: "candidate" });
	};

	planFix = (proposalId: string) => {
		this.planningFix = false;
		this.setChange({ changeProposalId: proposalId, role: "fix" });
	};

	setRole = (changeId: string, role: IncidentChangeRole) => {
		const change = this.brief?.changes.find((candidate) => candidate.id === changeId);
		if (!change) {
			return;
		}
		this.setChange({
			runtimeChangeId: change.attributes.runtimeChange?.id,
			changeProposalId: change.attributes.proposal?.id,
			role,
			note: change.attributes.note,
		});
	};

	removeChange = (changeId: string) => {
		if (!this.incidentId || this.changePending) {
			return;
		}
		this.removeChangeMutation.mutate({ path: { id: this.incidentId, changeId } });
	};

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

	retry = () => {
		void this.briefQuery.refetch();
	};

	private setChange(attributes: {
		role: IncidentChangeRole;
		runtimeChangeId?: string;
		changeProposalId?: string;
		note?: string;
	}) {
		if (!this.incidentId || this.changePending) {
			return;
		}
		this.setChangeMutation.mutate({ path: { id: this.incidentId }, body: { attributes } });
	}

	private async refresh() {
		await this.queryClient.invalidateQueries({
			queryKey: getIncidentBriefQueryKey({ path: { id: this.incidentId } }),
		});
	}

	private toastError(error: ApiError) {
		const display = errorDisplay(error);
		toast.error(display.title, { description: display.detail });
	}
}
