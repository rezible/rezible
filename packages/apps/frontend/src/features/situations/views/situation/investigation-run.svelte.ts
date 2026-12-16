import { Context, watch } from "runed";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import {
	type ApiError,
	getSituationBriefOptions,
	getInvestigationBudgetOptions,
	getInvestigationOptions,
	getInvestigationReportOptions,
	listInvestigationUserInputsOptions,
	retryAgentTurnMutation,
	updateInvestigationMutation,
} from "$lib/api";
import {
	isDefinitiveUnavailableError,
	isProvisionalReport,
	reportSummary,
	SITUATION_POLL_INTERVAL_MS,
	type ReportState,
} from "$features/situations/lib/model";
import { retryUnlessUnavailable, situationPolling } from "$features/situations/lib/queries";
import { budgetUsedMessage } from "$features/situations/lib/budget";
import {
	type HeldInvestigation,
	investigationRunStatus,
	investigationUpdateNotice,
	RETRY_REQUESTED_MESSAGE,
	RETRY_STATUS_REFRESH_FAILED_MESSAGE,
	retryFailedMessage,
	retryRefreshedMessage,
	retryUnconfirmedMessage,
	updateFailedMessage,
} from "$features/situations/lib/status";
import type { BriefLoad } from "$features/situations/lib/brief";
import { useUserSessionState } from "$lib/user-session.svelte";
import { useSituationController } from "./controller.svelte";

const idPath = (id?: string) => ({ id: id ?? "" });

/**
 * What the page offers while there is no investigation: starting one, without raising a candidate, or nothing
 * while it is closed or muted.
 */
export type InvestigationOffer = "start" | "none";

/**
 * The situation's investigation, its latest report, the investigation budget and the brief, with the update and
 * retry actions the overview and investigation views share.
 */
export class InvestigationRunController {
	private queryClient = useQueryClient();
	private session = useUserSessionState();
	private situation = useSituationController();

	constructor() {
		// The brief is not polled: each load looks up changes per service. It reloads when what it reflects may
		// have changed: the situation, the latest report or the investigation's latest turn.
		watch(
			() =>
				[
					this.situation.situation?.attributes.updatedAt,
					this.report?.id,
					this.investigationAttributes?.latestTurn?.id,
				] as const,
			() => {
				if (this.briefQuery.isFetched) {
					this.briefQuery.refetch();
				}
			},
			{ lazy: true }
		);
		watch(
			() => this.investigationId,
			() => this.resetRunActions(),
			{ lazy: true }
		);
	}

	investigationId = $derived(this.situation.investigationId);

	investigationQuery = createQuery(() => ({
		...getInvestigationOptions({ path: idPath(this.investigationId) }),
		enabled: !!this.investigationId,
		refetchInterval: (query) => {
			return isDefinitiveUnavailableError(query.state.error) ? false : SITUATION_POLL_INTERVAL_MS;
		},
		refetchIntervalInBackground: false,
		retry: retryUnlessUnavailable,
	}));

	investigationUnavailable = $derived(isDefinitiveUnavailableError(this.investigationQuery.error));
	investigation = $derived(this.investigationUnavailable ? undefined : this.investigationQuery.data?.data);
	investigationAttributes = $derived(this.investigation?.attributes);

	/** True only when the active sub-view mounts a `PageHeading` as the page `<h1>`. */
	showsContentHeading = $derived.by(() => {
		if (this.situation.isInvestigationView) {
			if (!this.investigationId || this.investigationUnavailable) {
				return false;
			}
			return Boolean(this.investigationAttributes) || !this.investigationQuery.isError;
		}
		return !this.situation.situationUnavailable && Boolean(this.situation.situation?.attributes);
	});

	reportQuery = createQuery(() => ({
		...getInvestigationReportOptions({ path: idPath(this.investigationId) }),
		enabled: !!this.investigationId,
		refetchInterval: (query) => {
			if ([401, 403].includes(query.state.error?.status ?? 0) || this.investigationUnavailable) {
				return false;
			}
			return SITUATION_POLL_INTERVAL_MS;
		},
		refetchIntervalInBackground: false,
		retry: retryUnlessUnavailable,
	}));

	/** The latest report; undefined while none is published or it is not readable. */
	report = $derived(
		this.investigationUnavailable || isDefinitiveUnavailableError(this.reportQuery.error)
			? undefined
			: (this.reportQuery.data?.data ?? undefined)
	);
	reportAccessLost = $derived([401, 403].includes(this.reportQuery.error?.status ?? 0));
	reportAttributes = $derived(this.report?.attributes);
	reportState = $derived(this.getReportState());

	budgetQuery = createQuery(() => ({
		...getInvestigationBudgetOptions({ path: idPath(this.session.org?.id) }),
		...situationPolling,
		enabled: !!this.session.org,
	}));
	/**
	 * Set while the organization's investigation budget is used: the one line saying why starting, updating,
	 * asking and retrying are disabled.
	 */
	budgetMessage = $derived(budgetUsedMessage(this.budgetQuery.data?.data));

	briefQuery = createQuery(() => ({
		...getSituationBriefOptions({ path: idPath(this.situation.situationId) }),
		enabled: !!this.situation.situationId,
		refetchOnWindowFocus: true,
		retry: retryUnlessUnavailable,
	}));
	briefLoad = $derived(this.getBriefLoad());
	/** A loaded brief whose latest refresh failed. */
	briefRefreshFailed = $derived(this.briefLoad.kind === "loaded" && this.briefQuery.isError);

	runStatus = $derived(investigationRunStatus(this.investigationAttributes));
	private held = $derived(this.getHeldInvestigation());
	updateNotice = $derived(
		investigationUpdateNotice(this.investigationAttributes, !!this.report, this.held, this.budgetMessage)
	);
	investigationOffer = $derived(this.getInvestigationOffer());

	updateMutation = createMutation(() => updateInvestigationMutation());
	retryMutation = createMutation(() => retryAgentTurnMutation());

	updateError = $state("");
	retryReconciling = $state(false);
	retryNeedsRefresh = $state(false);
	retryMessage = $state("");
	retryError = $state("");

	/**
	 * A failed latest turn can be retried while the situation is open, with or without a report, unless the
	 * conversation's history was removed.
	 */
	retryAvailable = $derived(
		!this.situation.situation?.attributes.closedAt &&
			this.investigationAttributes?.latestTurn?.status === "failed" &&
			!this.investigationAttributes.activeTurn &&
			!this.investigationAttributes.transcriptPrunedAt
	);
	retryDisabled = $derived(
		this.retryMutation.isPending ||
			this.retryReconciling ||
			this.retryNeedsRefresh ||
			!!this.budgetMessage
	);

	retryInvestigation = () => {
		this.investigationQuery.refetch();
	};

	retryReport = () => {
		this.reportQuery.refetch();
	};

	retryBrief = () => {
		this.briefQuery.refetch();
	};

	/** Starts one turn for pending evidence, even when automatic updates are paused. */
	updateNow = async () => {
		if (!this.investigationId || this.updateMutation.isPending) {
			return;
		}

		this.updateError = "";
		const path = idPath(this.investigationId);
		try {
			const updated = await this.updateMutation.mutateAsync({ path });
			this.queryClient.setQueryData(getInvestigationOptions({ path }).queryKey, updated);
		} catch (error) {
			this.updateError = updateFailedMessage((error as ApiError).detail);
		}
		await this.refreshInvestigation();
	};

	retryLatestFailedTurn = async () => {
		const latestTurn = this.investigationAttributes?.latestTurn;
		if (!this.retryAvailable || this.retryDisabled || !latestTurn) {
			return;
		}

		this.retryMessage = "";
		this.retryError = "";
		let accepted = false;
		let conflict = false;
		try {
			await this.retryMutation.mutateAsync({ path: { id: latestTurn.id } });
			accepted = true;
			this.retryMessage = RETRY_REQUESTED_MESSAGE;
		} catch (error) {
			const apiError = error as ApiError;
			conflict = apiError.code === "conflict";
			this.retryNeedsRefresh = true;
			this.retryError = retryFailedMessage(conflict, apiError.detail);
		}

		const refreshed = await this.reconcileRetryStatus();
		if (refreshed) {
			this.retryError = retryRefreshedMessage(accepted, conflict);
		} else {
			this.retryError = retryUnconfirmedMessage(accepted);
		}
	};

	refreshRetryStatus = async () => {
		if (this.retryReconciling) {
			return;
		}

		const refreshed = await this.reconcileRetryStatus();
		if (refreshed) {
			this.retryError = "";
		} else {
			this.retryError = RETRY_STATUS_REFRESH_FAILED_MESSAGE;
		}
	};

	/** Refreshes the investigation, its report and its questions after a run action. */
	private async refreshInvestigation() {
		if (!this.investigationId) {
			return;
		}
		const path = idPath(this.investigationId);
		await Promise.all([
			this.queryClient.invalidateQueries({ queryKey: getInvestigationOptions({ path }).queryKey }),
			this.queryClient.invalidateQueries({
				queryKey: getInvestigationReportOptions({ path }).queryKey,
			}),
			this.queryClient.invalidateQueries({
				queryKey: listInvestigationUserInputsOptions({ path, query: {} }).queryKey,
			}),
		]);
	}

	private async reconcileRetryStatus() {
		this.retryReconciling = true;
		try {
			await this.refreshInvestigation();
			this.retryNeedsRefresh = this.investigationQuery.isError;
		} catch {
			this.retryNeedsRefresh = true;
		} finally {
			this.retryReconciling = false;
		}
		return !this.retryNeedsRefresh;
	}

	private resetRunActions() {
		this.updateError = "";
		this.retryMessage = "";
		this.retryError = "";
		this.retryNeedsRefresh = false;
	}

	private getBriefLoad(): BriefLoad {
		const brief = this.briefQuery.data?.data;
		if (brief) {
			return { kind: "loaded", brief };
		}
		if (this.briefQuery.isError) {
			return { kind: "error" };
		}
		return { kind: "loading" };
	}

	/** A never-raised situation's investigation reflects evidence as of a time, whether watched or closed. */
	private getHeldInvestigation(): HeldInvestigation | undefined {
		const attributes = this.situation.situation?.attributes;
		if (!attributes || attributes.raisedAt) {
			return undefined;
		}
		if (attributes.closedAt) {
			return "closed";
		}
		return "watching";
	}

	private getInvestigationOffer(): InvestigationOffer | undefined {
		const situation = this.situation.situation;
		if (!situation || this.investigationId) {
			return undefined;
		}
		if (this.situation.stage === "closed" || situation.attributes.mutedAt) {
			return "none";
		}
		return "start";
	}

	private getReportState(): ReportState {
		const report = this.reportAttributes;
		if (report) {
			return {
				kind: "published",
				attributes: report,
				summary: reportSummary(report),
				provisional: isProvisionalReport(report),
				refreshFailed: this.reportQuery.isError,
			};
		}
		if (this.reportAccessLost) {
			return { kind: "unavailable" };
		}
		if (this.reportQuery.isPending) {
			return { kind: "loading" };
		}
		if (this.reportQuery.isError) {
			return { kind: "error" };
		}
		return { kind: "none" };
	}
}

const ctx = new Context<InvestigationRunController>("InvestigationRunController");
export const initInvestigationRunController = () => ctx.set(new InvestigationRunController());
export const useInvestigationRunController = () => ctx.get();
