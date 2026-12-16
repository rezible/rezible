import { page } from "$app/state";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context } from "runed";
import { toast } from "svelte-sonner";
import { z } from "zod";
import {
	confirmKnowledgeProposalMutation,
	getKnowledgeProposalOptions,
	getKnowledgeProposalQueryKey,
	listKnowledgeGraphEntitiesQueryKey,
	listKnowledgeProposalsOptions,
	listKnowledgeProposalsQueryKey,
	rejectKnowledgeProposalMutation,
	type ApiError,
	type KnowledgeProposal,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { ListFilters } from "$lib/list-filters.svelte";
import {
	confirmQuestion,
	impliedProposalViews,
	mergeImpactView,
	proposalView,
} from "$features/system/lib/catalogue/proposals";

export const matchStatusOptions = [
	{ value: "pending", label: "Pending" },
	{ value: "rejected", label: "Rejected" },
	{ value: "confirmed", label: "Confirmed" },
] as const;

const matchesParamsSchema = z.object({
	status: z
		.enum(matchStatusOptions.map((option) => option.value))
		.default("pending")
		.catch("pending"),
});

export class MatchesController {
	private queryClient = useQueryClient();

	filters = new ListFilters(matchesParamsSchema);

	// The proposal a link points at, such as the situation brief's unconfirmed match, in any status. It leads the
	// list.
	focusedProposalId = $derived(page.url.searchParams.get("proposal") ?? undefined);

	focusedProposalQuery = createQuery(() => ({
		...getKnowledgeProposalOptions({ path: { id: this.focusedProposalId ?? "" } }),
		enabled: !!this.focusedProposalId,
	}));

	focusedProposal = $derived.by(() => {
		const proposal = this.focusedProposalQuery.data?.data;
		if (!proposal) {
			return undefined;
		}
		return proposalView(proposal);
	});

	proposals = createPaginatedQuery({
		queryOptions: (pagination) =>
			listKnowledgeProposalsOptions({
				query: { status: [this.filters.committed.status], ...pagination },
			}),
	});

	proposalsQuery = $derived(this.proposals.query);

	// The focused proposal leads the list, so it is not repeated in it.
	proposalViews = $derived(
		(this.proposalsQuery.data?.data ?? [])
			.filter((proposal) => proposal.id !== this.focusedProposalId)
			.map((proposal) => proposalView(proposal))
	);

	// Confirming reads the proposal again, for what the merge would settle, before asking. The dialog keeps
	// naming its proposal until it has animated closed.
	confirmOpen = $state(false);
	confirmCandidateId = $state<string>();
	confirmError = $state.raw<ApiError>();

	// Always read afresh, so the dialog never asks about a cached state of the proposal.
	private confirmCandidateQuery = createQuery(() => ({
		...getKnowledgeProposalOptions({ path: { id: this.confirmCandidateId ?? "" } }),
		enabled: !!this.confirmCandidateId,
		staleTime: 0,
	}));

	private confirmCandidate = $derived.by(() => {
		const proposal = this.confirmCandidateQuery.data?.data;
		if (proposal?.id !== this.confirmCandidateId) {
			return undefined;
		}
		return proposal;
	});

	private confirmMutation = createMutation(() => confirmKnowledgeProposalMutation());
	confirming = $derived(this.confirmMutation.isPending);

	confirmCandidateLoading = $derived(!!this.confirmCandidateId && this.confirmCandidateQuery.isPending);
	// A refetch after a conflict may show the proposal already confirmed by someone else.
	canMerge = $derived(
		!!this.confirmCandidate &&
			this.confirmCandidate.attributes.status !== "confirmed" &&
			!this.confirmCandidateQuery.isFetching &&
			!this.confirming
	);
	confirmCandidateLoadError = $derived(this.confirmCandidateQuery.error ?? undefined);
	confirmCandidateQuestion = $derived(
		this.confirmCandidate ? confirmQuestion(this.confirmCandidate) : undefined
	);
	confirmCandidateImplies = $derived(impliedProposalViews(this.confirmCandidate?.attributes.implies ?? []));
	confirmCandidateImpact = $derived.by(() => {
		const impact = this.confirmCandidate?.attributes.mergeImpact;
		if (!impact) {
			return undefined;
		}
		return mergeImpactView(impact);
	});

	requestConfirm = (proposalId: string) => {
		this.confirmCandidateId = proposalId;
		this.confirmError = undefined;
		this.confirmOpen = true;
	};

	cancelConfirm = () => {
		if (this.confirming) {
			return;
		}
		this.confirmOpen = false;
	};

	// A dialog reopened for another proposal before the close finished keeps its new proposal.
	confirmDialogSettled = (open: boolean) => {
		if (!open && !this.confirmOpen) {
			this.confirmCandidateId = undefined;
			this.confirmError = undefined;
		}
	};

	confirm = async () => {
		const proposal = this.confirmCandidate;
		if (!proposal || !this.confirmOpen || this.confirming) {
			return;
		}

		this.confirmError = undefined;
		try {
			// The server refuses the merge if what it changes is no longer what the dialog shows.
			const expectedMergeImpact = proposal.attributes.mergeImpact?.fingerprint ?? "";
			await this.confirmMutation.mutateAsync({
				path: { id: proposal.id },
				body: { attributes: { expectedMergeImpact } },
			});
		} catch (error) {
			this.confirmError = error as ApiError;
			await this.refreshAfterConflict(proposal.id, this.confirmError);
			return;
		}

		this.confirmOpen = false;
		toast.success(confirmedMessage(proposal));
		await this.refreshAfterDecision(proposal.id);
	};

	private rejectMutation = createMutation(() => rejectKnowledgeProposalMutation());
	rejectingId = $state<string>();
	rejectError = $state.raw<{ proposalId: string; error: ApiError }>();

	reject = async (proposalId: string) => {
		if (this.rejectingId) {
			return;
		}

		this.rejectingId = proposalId;
		this.rejectError = undefined;
		try {
			await this.rejectMutation.mutateAsync({ path: { id: proposalId } });
			toast.success("Rejected the match.");
		} catch (error) {
			this.rejectError = { proposalId, error: error as ApiError };
			this.rejectingId = undefined;
			await this.refreshAfterConflict(proposalId, this.rejectError.error);
			return;
		}

		this.rejectingId = undefined;

		await this.refreshAfterDecision(proposalId);
	};

	rejectErrorFor(proposalId: string): ApiError | undefined {
		if (this.rejectError?.proposalId !== proposalId) {
			return undefined;
		}
		return this.rejectError.error;
	}

	// A conflict means someone else decided first; show what they decided.
	private async refreshAfterConflict(proposalId: string, error: ApiError) {
		if (error.code === "conflict") {
			await this.refreshAfterDecision(proposalId);
		}
	}

	// A decision changes the proposal lists, and a merge changes the entities and their aliases. It can also
	// settle the focused proposal, as an implied confirmation.
	private async refreshAfterDecision(proposalId: string) {
		const proposalIds = new Set([proposalId]);
		if (this.focusedProposalId) {
			proposalIds.add(this.focusedProposalId);
		}
		const proposalRefreshes = [...proposalIds].map((id) =>
			this.queryClient.invalidateQueries({ queryKey: getKnowledgeProposalQueryKey({ path: { id } }) })
		);
		await Promise.all([
			this.queryClient.invalidateQueries({ queryKey: listKnowledgeProposalsQueryKey() }),
			this.queryClient.invalidateQueries({ queryKey: listKnowledgeGraphEntitiesQueryKey() }),
			...proposalRefreshes,
		]);
	}
}

function confirmedMessage(proposal: KnowledgeProposal): string {
	const [first, second] = proposal.attributes.values.map((value) => value.value);
	return `Merged ${first} and ${second}.`;
}

const ctx = new Context<MatchesController>("MatchesController");
export const initMatchesController = () => ctx.set(new MatchesController());
export const useMatchesController = () => ctx.get();
