import { page } from "$app/state";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context } from "runed";
import { toast } from "svelte-sonner";
import { z } from "zod";
import {
	confirmKnowledgeProposalMutation,
	getKnowledgeProposalOptions,
	getKnowledgeProposalQueryKey,
	listKnowledgeGraphEntitiesOptions,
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
	entityRowView,
	impliedProposalViews,
	mergeImpactView,
	possibleMatchesByEntity,
	proposalView,
} from "$features/system/lib/catalogue/proposals";

export const catalogueTabOptions = [
	{ value: "services", label: "Services" },
	{ value: "withdrawn", label: "Withdrawn" },
] as const;
type CatalogueTab = (typeof catalogueTabOptions)[number]["value"];

const catalogueParamsSchema = z.object({
	tab: z
		.enum(catalogueTabOptions.map((option) => option.value))
		.default("services")
		.catch("services"),
	search: z.string().default("").catch(""),
});

// Withdrawn entities of any category are listed together.
const tabEntityFilters: Record<
	CatalogueTab,
	{ category?: ["container"]; kind?: [string]; withdrawn?: true }
> = {
	services: { category: ["container"], kind: ["service"] },
	withdrawn: { withdrawn: true },
};

/** Proposals shown in each list on the page; the rest are counted. */
const PROPOSAL_PREVIEW_SIZE = 10;
/** One request covers the proposals naming a page of entities. */
const POSSIBLE_MATCHES_PAGE_SIZE = 50;

export class CatalogueController {
	private queryClient = useQueryClient();

	filters = new ListFilters(catalogueParamsSchema, { debounce: ["search"] });

	// The proposal a link points at, such as the situation brief's unconfirmed match, in any status.
	focusedProposalId = $derived(page.url.searchParams.get("proposal") ?? undefined);

	/** Shows a proposal at the top of the catalogue, keeping the tab, filter and page. */
	proposalHref = (proposalId: string): string => {
		const params = new URLSearchParams(page.url.searchParams);
		params.set("proposal", proposalId);
		return `${page.url.pathname}?${params.toString()}`;
	};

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

	pendingProposals = createPaginatedQuery({
		source: "local",
		queryOptions: () =>
			listKnowledgeProposalsOptions({
				query: { status: ["pending"], page: 1, pageSize: PROPOSAL_PREVIEW_SIZE },
			}),
	});

	pendingQuery = $derived(this.pendingProposals.query);
	pendingViews = $derived((this.pendingQuery.data?.data ?? []).map((proposal) => proposalView(proposal)));
	pendingTotal = $derived(this.pendingQuery.data?.pagination.total ?? 0);

	showRejected = $state(false);

	rejectedProposals = createPaginatedQuery({
		source: "local",
		queryOptions: () => ({
			...listKnowledgeProposalsOptions({
				query: { status: ["rejected"], page: 1, pageSize: PROPOSAL_PREVIEW_SIZE },
			}),
			enabled: this.showRejected,
		}),
	});

	rejectedQuery = $derived(this.rejectedProposals.query);
	rejectedViews = $derived((this.rejectedQuery.data?.data ?? []).map((proposal) => proposalView(proposal)));
	rejectedTotal = $derived(this.rejectedQuery.data?.pagination.total ?? 0);

	entities = createPaginatedQuery({
		queryOptions: (pagination) =>
			listKnowledgeGraphEntitiesOptions({
				query: {
					...tabEntityFilters[this.filters.committed.tab],
					search: this.filters.committed.search.trim() || undefined,
					...pagination,
				},
			}),
	});

	entitiesQuery = $derived(this.entities.query);

	private pageEntityIds = $derived((this.entitiesQuery.data?.data ?? []).map((entity) => entity.id));

	// One request finds the pending proposals naming any entity on the page.
	private possibleMatchesQuery = createQuery(() => ({
		...listKnowledgeProposalsOptions({
			query: {
				status: ["pending"],
				entityId: this.pageEntityIds,
				page: 1,
				pageSize: POSSIBLE_MATCHES_PAGE_SIZE,
			},
		}),
		enabled: this.pageEntityIds.length > 0,
	}));

	private possibleMatches = $derived(possibleMatchesByEntity(this.possibleMatchesQuery.data?.data ?? []));

	entityRows = $derived(
		(this.entitiesQuery.data?.data ?? []).map((entity) => entityRowView(entity, this.possibleMatches))
	);

	// Confirming reads the proposal again, for what the merge would settle, before asking.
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
	};

	cancelConfirm = () => {
		if (this.confirming) {
			return;
		}
		this.confirmCandidateId = undefined;
		this.confirmError = undefined;
	};

	confirm = async () => {
		const proposal = this.confirmCandidate;
		if (!proposal || this.confirming) {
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

		this.confirmCandidateId = undefined;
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

const ctx = new Context<CatalogueController>("CatalogueController");
export const initCatalogueController = () => ctx.set(new CatalogueController());
export const useCatalogueController = () => ctx.get();
