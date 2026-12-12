import {
	acceptProposedOperationalLearningMutation,
	confirmOperationalLearningMutation,
	createOperationalLearningMutation,
	getOperationalLearningQueryKey,
	listEnvironmentsOptions,
	listInboxItemsQueryKey,
	listOperationalLearningsOptions,
	listOperationalLearningsQueryKey,
	retireOperationalLearningMutation,
	supersedeOperationalLearningMutation,
	type ApiError,
	type OperationalLearning,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context } from "runed";
import { toast } from "svelte-sonner";

import {
	canWriteAbout,
	contentFromForm,
	emptyLearningForm,
	learningFormFromLearning,
	type LearningForm,
	type LearningSubject,
} from "$features/learnings/lib/form";

function listQuery(subject: LearningSubject) {
	const status = ["active" as const];
	if (subject.kind === "relationship") {
		return { relationshipId: subject.id, status };
	}
	if (subject.kind === "situation") {
		return { situationId: subject.id, status };
	}
	return { entityId: subject.id, status };
}

// Created once the subject is known, and without keeping another query's rows as placeholders.
function createLearningsQuery(subject: LearningSubject) {
	const query = listQuery(subject);
	return createPaginatedQuery({
		source: "local",
		keepPreviousQueryData: false,
		queryOptions: (pagination) => listOperationalLearningsOptions({ query: { ...query, ...pagination } }),
	});
}

/**
 * What a member does to a learning they are shown: confirm, replace with edited or proposed text, or retire. A
 * learning panel and a learning's own page share it, so a conflict resolves the same way from either.
 */
export class LearningActionsController {
	protected queryClient = useQueryClient();

	/** Set on a panel, where new learnings are written about the subject. */
	readonly subject: LearningSubject | undefined;
	private onReplaced: ((replacement: OperationalLearning) => void) | undefined;

	constructor(
		subject: LearningSubject | undefined,
		onReplaced?: (replacement: OperationalLearning) => void
	) {
		this.subject = subject;
		this.onReplaced = onReplaced;
	}

	private environmentsQuery = createQuery(() => listEnvironmentsOptions());
	environments = $derived(this.environmentsQuery.data?.data ?? []);

	// The form is open to write a new learning, or to supersede the learning it holds.
	formOpen = $state(false);
	superseding = $state<OperationalLearning>();
	form = $state<LearningForm>(emptyLearningForm());
	formError = $state<ApiError>();

	retiringId = $state<string>();
	retireReason = $state("");
	actionError = $state<ApiError>();

	openSupersede = (learning: OperationalLearning) => {
		this.superseding = learning;
		this.form = learningFormFromLearning(learning);
		this.formError = undefined;
		this.formOpen = true;
	};

	closeForm = () => {
		this.formOpen = false;
		this.superseding = undefined;
		this.formError = undefined;
	};

	// A change to a learning shows on its page and its panels, and can resolve its conflict in Home.
	private async invalidateLearning(id: string) {
		await Promise.all([
			this.queryClient.invalidateQueries({ queryKey: listOperationalLearningsQueryKey() }),
			this.queryClient.invalidateQueries({
				queryKey: getOperationalLearningQueryKey({ path: { id } }),
			}),
			this.queryClient.invalidateQueries({ queryKey: listInboxItemsQueryKey() }),
		]);
	}

	private async onActionError(id: string, err: ApiError) {
		this.actionError = err;
		// A conflict means the learning changed since it was shown; show it as it is now.
		if (err.code === "conflict") {
			await this.invalidateLearning(id);
		}
	}

	private async onWritten(message: string, written: OperationalLearning, replacedId?: string) {
		this.closeForm();
		toast.success(message);
		await this.invalidateLearning(replacedId ?? written.id);
		if (replacedId) {
			this.onReplaced?.(written);
		}
	}

	private createMut = createMutation(() => ({
		...createOperationalLearningMutation(),
		onSuccess: async (response) => {
			await this.onWritten("Learning saved.", response.data);
		},
		onError: (err: ApiError) => {
			this.formError = err;
		},
	}));

	private supersedeMut = createMutation(() => ({
		...supersedeOperationalLearningMutation(),
		onSuccess: async (response, variables) => {
			const message = "Learning replaced. Citations of the old text still show it.";
			await this.onWritten(message, response.data, variables.path.id);
		},
		onError: (err: ApiError) => {
			this.formError = err;
		},
	}));

	saving = $derived(this.createMut.isPending || this.supersedeMut.isPending);
	canSave = $derived(this.form.body.trim() !== "" && !this.saving);

	save = () => {
		if (!this.canSave) {
			return;
		}
		if (this.superseding) {
			const attributes = contentFromForm(this.form, this.subject, this.superseding);
			this.supersedeMut.mutate({ path: { id: this.superseding.id }, body: { attributes } });
			return;
		}
		if (!this.subject) {
			return;
		}
		const attributes = contentFromForm(this.form, this.subject, undefined);
		this.createMut.mutate({ body: { attributes } });
	};

	private confirmMut = createMutation(() => ({
		...confirmOperationalLearningMutation(),
		onSuccess: async (response) => {
			this.actionError = undefined;
			toast.success("Learning confirmed.");
			await this.invalidateLearning(response.data.id);
		},
		onError: async (err: ApiError, variables) => {
			await this.onActionError(variables.path.id, err);
		},
	}));

	private retireMut = createMutation(() => ({
		...retireOperationalLearningMutation(),
		onSuccess: async (response) => {
			this.actionError = undefined;
			this.retiringId = undefined;
			toast.success("Learning retired.");
			await this.invalidateLearning(response.data.id);
		},
		onError: async (err: ApiError, variables) => {
			await this.onActionError(variables.path.id, err);
		},
	}));

	private acceptProposedMut = createMutation(() => ({
		...acceptProposedOperationalLearningMutation(),
		onSuccess: async (response, variables) => {
			this.actionError = undefined;
			await this.onWritten(
				"Learning replaced with the proposed text.",
				response.data,
				variables.path.id
			);
		},
		onError: async (err: ApiError, variables) => {
			await this.onActionError(variables.path.id, err);
		},
	}));

	acting = $derived(
		this.confirmMut.isPending || this.retireMut.isPending || this.acceptProposedMut.isPending
	);

	confirm = (learning: OperationalLearning) => {
		this.confirmMut.mutate({ path: { id: learning.id } });
	};

	/** Accepts the proposed text the member is shown; the server refuses it if a newer one was proposed. */
	acceptProposed = (learning: OperationalLearning) => {
		const proposedBody = learning.attributes.proposedReplacement;
		if (!proposedBody) {
			return;
		}
		this.acceptProposedMut.mutate({ path: { id: learning.id }, body: { attributes: { proposedBody } } });
	};

	startRetire = (learning: OperationalLearning) => {
		this.retiringId = learning.id;
		this.retireReason = "";
	};

	cancelRetire = () => {
		this.retiringId = undefined;
	};

	retire = () => {
		if (!this.retiringId) {
			return;
		}
		const attributes = { reason: this.retireReason.trim() };
		this.retireMut.mutate({ path: { id: this.retiringId }, body: { attributes } });
	};
}

/**
 * The learnings of one subject. A panel is keyed by its subject, so a newly selected subject gets a new
 * controller rather than the previous one's rows, form or pending mutations.
 */
export class OperationalLearningsController extends LearningActionsController {
	declare readonly subject: LearningSubject;
	learningsPaginatedQuery: ReturnType<typeof createLearningsQuery>;

	constructor(subject: LearningSubject) {
		super(subject);
		this.learningsPaginatedQuery = createLearningsQuery(subject);
	}

	get learningsQuery() {
		return this.learningsPaginatedQuery.query;
	}

	// Active learnings beyond the first page, which the panel counts rather than lists.
	moreCount = $derived.by(() => {
		const data = this.learningsQuery.data;
		if (!data) {
			return 0;
		}
		return Math.max(0, data.pagination.total - data.data.length);
	});

	get canAdd() {
		return canWriteAbout(this.subject);
	}

	get emptyText() {
		return this.subject.kind === "situation" ? "No learnings extracted yet." : "No learnings yet.";
	}

	openNew = () => {
		this.superseding = undefined;
		this.form = emptyLearningForm();
		this.formError = undefined;
		this.formOpen = true;
	};
}

const ctx = new Context<LearningActionsController>("LearningActionsController");
export const initOperationalLearningsController = (subject: LearningSubject) => {
	const controller = new OperationalLearningsController(subject);
	ctx.set(controller);
	return controller;
};
/** Shares a learning page's actions with the learning item and form it renders. */
export const provideLearningActions = (controller: LearningActionsController) => ctx.set(controller);
export const useLearningActions = () => ctx.get();
