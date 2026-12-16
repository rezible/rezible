import {
	createMutation,
	createQueries,
	useQueryClient,
	type CreateQueryResult,
} from "@tanstack/svelte-query";
import { SvelteSet } from "svelte/reactivity";
import {
	getInvestigationFindingOptions,
	getInvestigationOptions,
	getInvestigationReportOptions,
	listInvestigationFindingsOptions,
	listInvestigationHypothesesOptions,
	listInvestigationUserInputsOptions,
	listInvestigationUserInputsQueryKey,
	submitInvestigationUserInputMutation,
	type InvestigationFinding,
	type ListInvestigationUserInputsResponse,
	type ApiError,
	type InvestigationUserInput,
	type AgentTurnStatusOverview,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { Context, watch } from "runed";
import { SITUATION_POLL_INTERVAL_MS, isDefinitiveUnavailableError } from "$features/situations/lib/model";
import { retryUnlessUnavailable } from "$features/situations/lib/queries";
import {
	buildCitationIndex,
	buildFindingViews,
	buildHypothesisViews,
	citationViews,
	referenceNumbers,
	findingRow,
	hypothesisRow,
	type CitationView,
	type OutputRow,
} from "$features/situations/lib/investigation-outputs";

import { CANDIDATE_NOT_INVESTIGATED_MESSAGE } from "$features/situations/lib/status";
import { useSituationController } from "../controller.svelte";
import { useSituationLifecycleController } from "../lifecycle.svelte";
import { useInvestigationRunController } from "../investigation-run.svelte";
import { SourceInspection } from "$features/situations/lib/sourceInspection.svelte";

export const OUTPUT_PAGE_SIZE = 50;

const idPath = (id?: string) => ({ id: id ?? "" });

function userInputStatusLabel(turn: AgentTurnStatusOverview | null) {
	switch (turn?.status) {
		case "queued":
			return "Queued";
		case "running":
			return "Running";
		case "completed":
			return "Completed";
		case "failed":
			return "Failed";
		case "aborted":
			return "Aborted";
		default:
			return "Waiting";
	}
}

type OutputList = {
	name: string;
	label: string;
	query: CreateQueryResult<{ data: unknown[] }, ApiError>;
	rows: OutputRow[];
	total: number;
};

export class SituationInvestigationController {
	situation = useSituationController();
	lifecycle = useSituationLifecycleController();
	run = useInvestigationRunController();
	private queryClient = useQueryClient();

	inspection = new SourceInspection();
	questionDraft = $state("");
	questionValidationError = $state(false);
	questionError = $state("");
	submittedQuestion = $state<InvestigationUserInput>();
	expandedQuestionIds = new SvelteSet<string>();
	private submissionAttempt = $state<{ text: string; key: string }>();
	private answerSelectionRefreshes = new SvelteSet<string>();

	questionSubmitMutation = createMutation(() => submitInvestigationUserInputMutation());

	questionPage = createPaginatedQuery<
		ListInvestigationUserInputsResponse,
		ListInvestigationUserInputsResponse,
		ReturnType<typeof listInvestigationUserInputsQueryKey>
	>({
		queryOptions: (pagination) => ({
			...listInvestigationUserInputsOptions({
				path: idPath(this.run.investigationId),
				query: pagination,
			}),
			enabled: !!this.run.investigationId,
			refetchInterval: (query) => {
				if (isDefinitiveUnavailableError(query.state.error) || this.run.investigationUnavailable) {
					return false;
				}
				return SITUATION_POLL_INTERVAL_MS;
			},
			refetchIntervalInBackground: false,
			retry: retryUnlessUnavailable,
		}),
		resetWhen: () => this.run.investigationId,
		keepPreviousQueryData: false,
	});
	questionQuery = $derived(this.questionPage.query);

	private findingsPage = createPaginatedQuery({
		source: "local",
		queryOptions: () => ({
			...listInvestigationFindingsOptions({
				path: idPath(this.run.investigationId),
				query: { page: 1, pageSize: OUTPUT_PAGE_SIZE },
			}),
			enabled: !!this.run.investigationId,
			refetchInterval: (query: { state: { error: ApiError | null } }) =>
				this.outputRefetchInterval(query.state.error),
			refetchIntervalInBackground: false,
			retry: retryUnlessUnavailable,
		}),
	});
	findingsQuery = $derived(this.findingsPage.query);

	private hypothesesPage = createPaginatedQuery({
		source: "local",
		queryOptions: () => ({
			...listInvestigationHypothesesOptions({
				path: idPath(this.run.investigationId),
				query: { page: 1, pageSize: OUTPUT_PAGE_SIZE },
			}),
			enabled: !!this.run.investigationId,
			refetchInterval: (query: { state: { error: ApiError | null } }) =>
				this.outputRefetchInterval(query.state.error),
			refetchIntervalInBackground: false,
			retry: retryUnlessUnavailable,
		}),
	});
	hypothesesQuery = $derived(this.hypothesesPage.query);

	private findingItems = $derived(this.findingsQuery.data?.data ?? []);
	private hypothesisItems = $derived(this.hypothesesQuery.data?.data ?? []);
	private citationIndex = $derived(
		buildCitationIndex(this.run.reportAttributes, this.findingItems, this.hypothesisItems)
	);

	findings = $derived(buildFindingViews(this.findingItems, this.citationIndex));
	hypotheses = $derived(buildHypothesisViews(this.hypothesisItems, this.citationIndex));
	findingRows = $derived(this.findings.map(findingRow));
	hypothesisRows = $derived(this.hypotheses.map(hypothesisRow));
	private findingsTotal = $derived(this.findingsQuery.data?.pagination.total ?? 0);
	private hypothesesTotal = $derived(this.hypothesesQuery.data?.pagination.total ?? 0);
	reportCitations = $derived(
		citationViews(this.run.reportAttributes?.references ?? [], this.citationIndex)
	);
	citedEvidenceCount = $derived(this.citationIndex.size);
	conclusion = $derived(this.getConclusion());
	expandedOutputIds = new SvelteSet<string>();
	questionInputsUnavailable = $derived(
		isDefinitiveUnavailableError(this.questionQuery.error) || this.run.investigationUnavailable
	);
	questionInputs = $derived(this.questionInputsUnavailable ? [] : (this.questionQuery.data?.data ?? []));
	questionSuccessMessage = $derived(this.getQuestionSuccessMessage());

	expandedAnswerInputs = $derived(this.getExpandedAnswerInputs());

	expandedAnswerQueries = createQueries(() => ({
		queries: this.expandedAnswerInputs.map((input) => {
			const versionId = input.attributes.answerVersionId ?? "";
			return {
				...getInvestigationFindingOptions({
					path: { id: this.run.investigationId ?? "", versionId },
				}),
				enabled: !!this.run.investigationId && !!versionId,
				refetchInterval: (query: { state: { error: ApiError | null } }) => {
					if (
						isDefinitiveUnavailableError(query.state.error) ||
						this.run.investigationUnavailable
					) {
						return false;
					}
					return SITUATION_POLL_INTERVAL_MS;
				},
				refetchIntervalInBackground: false,
				retry: retryUnlessUnavailable,
			};
		}),
	}));

	answerRows = $derived(this.buildAnswerRows());

	questionSubmitting = $derived(this.questionSubmitMutation.isPending);

	/** Set once the conversation's history was removed, with its original question; it cannot continue. */
	get transcriptPruned() {
		return !!this.run.investigationAttributes?.transcriptPrunedAt;
	}

	/** What the empty state says without an investigation; an open candidate can start one without raising. */
	get emptyDescription() {
		if (this.situation.stage === "candidate" && this.run.investigationOffer === "start") {
			return CANDIDATE_NOT_INVESTIGATED_MESSAGE;
		}
		return "Start an investigation to gather evidence, findings and hypotheses for this situation.";
	}

	toggleOutput = (id: string) => {
		if (this.expandedOutputIds.has(id)) {
			this.expandedOutputIds.delete(id);
			return;
		}
		this.expandedOutputIds.add(id);
	};

	/** Everything a findings or hypotheses list needs to render. */
	outputList(kind: "findings" | "hypotheses"): OutputList {
		if (kind === "findings") {
			return {
				name: "findings",
				label: "Findings",
				query: this.findingsQuery,
				rows: this.findingRows,
				total: this.findingsTotal,
			};
		}
		return {
			name: "hypotheses",
			label: "Hypotheses",
			query: this.hypothesesQuery,
			rows: this.hypothesisRows,
			total: this.hypothesesTotal,
		};
	}

	openCitation = (citation: CitationView, trigger: HTMLElement) => {
		this.inspection.openEvidence(citation.id, trigger);
	};

	constructor() {
		watch(
			() => this.run.investigationId,
			() => this.resetInteractionState(),
			{ lazy: true }
		);
		watch(
			() => this.answerRows,
			() => {
				void this.refetchStaleAnswerSelection();
			}
		);
	}

	updateQuestionDraft = (text: string) => {
		if (this.submissionAttempt && this.submissionAttempt.text !== text) {
			this.submissionAttempt = undefined;
			this.questionError = "";
		}
		this.questionDraft = text;
		if (text.trim()) {
			this.questionValidationError = false;
		}
	};

	submitQuestion = async () => {
		if (this.questionSubmitting) {
			return;
		}

		const text = this.questionDraft;
		if (!text.trim()) {
			this.questionValidationError = true;
			return;
		}

		if (!this.run.investigationId) {
			return;
		}

		this.questionValidationError = false;
		this.questionError = "";
		this.submittedQuestion = undefined;
		if (!this.submissionAttempt || this.submissionAttempt.text !== text) {
			this.submissionAttempt = { text, key: crypto.randomUUID() };
		}

		let submitted: InvestigationUserInput;
		try {
			const response = await this.questionSubmitMutation.mutateAsync({
				path: { id: this.run.investigationId },
				body: { text, submissionKey: this.submissionAttempt.key },
			});
			submitted = response.data;
		} catch (error) {
			this.questionError = (error as ApiError).detail ?? "The question could not be submitted.";
			return;
		}

		this.questionDraft = "";
		this.submissionAttempt = undefined;
		this.submittedQuestion = submitted;

		const refreshed = await this.refreshVisibleInvestigationData();
		const pagination = refreshed.data?.pagination;
		if (!refreshed.isError && pagination) {
			const pageSize = this.questionPage.paginator.pageSize;
			const lastPage = Math.max(1, Math.ceil(pagination.total / pageSize));
			this.questionPage.paginator.setPage(lastPage);
		}
	};

	toggleAnswer = (inputId: string) => {
		if (this.expandedQuestionIds.has(inputId)) {
			this.expandedQuestionIds.delete(inputId);
			return;
		}
		this.expandedQuestionIds.add(inputId);
	};

	private async refreshVisibleInvestigationData() {
		if (!this.run.investigationId) {
			return this.questionQuery.refetch();
		}

		const path = idPath(this.run.investigationId);
		const invalidations = [
			this.queryClient.invalidateQueries({
				queryKey: getInvestigationOptions({ path }).queryKey,
			}),
			this.queryClient.invalidateQueries({
				queryKey: getInvestigationReportOptions({ path }).queryKey,
			}),
			this.queryClient.invalidateQueries({
				queryKey: listInvestigationUserInputsOptions({ path, query: {} }).queryKey,
				refetchType: "none",
			}),
		];

		for (const input of this.expandedAnswerInputs) {
			const versionId = input.attributes.answerVersionId;
			if (versionId) {
				invalidations.push(
					this.queryClient.invalidateQueries({
						queryKey: getInvestigationFindingOptions({
							path: { id: this.run.investigationId, versionId },
						}).queryKey,
					})
				);
			}
		}

		await Promise.all(invalidations);
		return this.questionQuery.refetch();
	}

	private async refetchStaleAnswerSelection() {
		let shouldRefetch = false;

		for (const row of this.answerRows) {
			if (!row.answerNeedsUpdate) {
				continue;
			}
			const key = `${row.input.id}:${row.input.attributes.answerVersionId}`;
			if (!this.answerSelectionRefreshes.has(key)) {
				this.answerSelectionRefreshes.add(key);
				shouldRefetch = true;
			}
		}

		if (shouldRefetch) {
			await this.questionQuery.refetch();
		}
	}

	private getConclusion() {
		const report = this.run.reportState;
		if (report.kind === "published") {
			return report.summary;
		}
		return undefined;
	}

	private outputRefetchInterval(error: ApiError | null) {
		if (isDefinitiveUnavailableError(error) || this.run.investigationUnavailable) {
			return false;
		}
		return SITUATION_POLL_INTERVAL_MS;
	}

	private resetInteractionState() {
		this.expandedOutputIds.clear();
		this.inspection.reset();
		this.questionDraft = "";
		this.questionValidationError = false;
		this.questionError = "";
		this.submissionAttempt = undefined;
		this.submittedQuestion = undefined;
		this.expandedQuestionIds.clear();
		this.answerSelectionRefreshes.clear();
	}

	private getQuestionSuccessMessage() {
		const input = this.submittedQuestion;
		if (!input) {
			return "";
		}

		const turn = input.attributes.agentTurn;
		const status = userInputStatusLabel(turn);
		if (turn?.status === "completed" && !input.attributes.answerVersionId) {
			return `Question submitted. Status: ${status}. No answer was published.`;
		}
		if (input.attributes.answerVersionId) {
			return `Question submitted. Status: ${status}. An answer is available.`;
		}
		return `Question submitted. Status: ${status}.`;
	}

	private getExpandedAnswerInputs() {
		const inputs: InvestigationUserInput[] = [];
		for (const input of this.questionInputs) {
			if (this.expandedQuestionIds.has(input.id) && input.attributes.answerVersionId) {
				inputs.push(input);
			}
		}
		return inputs;
	}

	private buildAnswerRows() {
		const rows = [];
		let answerQueryIndex = 0;

		for (const input of this.questionInputs) {
			const expanded = this.expandedQuestionIds.has(input.id);
			const versionId = input.attributes.answerVersionId;
			let answerQuery: (typeof this.expandedAnswerQueries)[number] | undefined;
			if (expanded && versionId) {
				answerQuery = this.expandedAnswerQueries[answerQueryIndex];
				answerQueryIndex += 1;
			}
			const queriedAnswer = answerQuery?.data?.data;
			const answerUnavailable = isDefinitiveUnavailableError(answerQuery?.error);
			const answerNeedsUpdate =
				!!queriedAnswer && !["running", "completed"].includes(queriedAnswer.attributes.turnStatus);
			let answer: InvestigationFinding | undefined;
			if (!answerUnavailable && !answerNeedsUpdate) {
				answer = queriedAnswer;
			}

			const answerReferences = answer?.attributes.references ?? [];
			const answerNumbers = referenceNumbers(answerReferences);

			const turn = input.attributes.agentTurn;
			rows.push({
				input,
				submittedAt: input.attributes.createdAt,
				answerPublishedAt: answer?.attributes.createdAt,
				statusLabel: userInputStatusLabel(turn),
				noAnswerPublished: turn?.status === "completed" && !input.attributes.answerVersionId,
				hasSelectedAnswer: !!versionId,
				expanded,
				answerQuery,
				answer,
				answerCitations: citationViews(answerReferences, answerNumbers),
				answerUnavailable,
				answerNeedsUpdate,
				answerStale: !!answer && !!answerQuery?.isError,
				answerPending: !!answerQuery?.isPending && !answerQuery.data,
				answerLoadFailed: !!answerQuery?.isError && !answerQuery.data && !answerUnavailable,
			});
		}
		return rows;
	}
}

const ctx = new Context<SituationInvestigationController>("SituationInvestigationController");
export const initSituationInvestigationController = () => ctx.set(new SituationInvestigationController());
export const useSituationInvestigationController = () => ctx.get();

export type InvestigationQuestionRow = SituationInvestigationController["answerRows"][number];
