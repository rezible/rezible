import {
	flagOperationalLearningMutation,
	getOperationalLearningQueryKey,
	listInboxItemsQueryKey,
	listOperationalLearningsQueryKey,
	type ApiError,
} from "$lib/api";
import { createMutation, useQueryClient } from "@tanstack/svelte-query";
import { toast } from "svelte-sonner";

import { useUserSessionState } from "$lib/user-session.svelte";

/** Flags one learning a finding cited as wrong or stale, which puts it in every member's Home for review. */
export class FlagLearningController {
	private queryClient = useQueryClient();
	private session = useUserSessionState();
	private learningId: () => string;

	constructor(learningId: () => string) {
		this.learningId = learningId;
	}

	open = $state(false);
	rationale = $state("");
	proposedBody = $state("");
	error = $state<ApiError>();

	private flagMut = createMutation(() => ({
		...flagOperationalLearningMutation(),
		onSuccess: async (response) => {
			this.open = false;
			this.rationale = "";
			this.proposedBody = "";
			this.error = undefined;
			// A learning already flagged keeps its first flag, which may be someone else's.
			const review = response.data.attributes.pendingReview;
			if (review?.flaggedByUserId && review.flaggedByUserId !== this.session.user?.id) {
				toast.info(`${review.flaggedByName} already flagged it. It waits for review in Home.`);
			} else {
				toast.success("Flagged. The learning waits for review in Home.");
			}
			await Promise.all([
				this.queryClient.invalidateQueries({ queryKey: listOperationalLearningsQueryKey() }),
				this.queryClient.invalidateQueries({
					queryKey: getOperationalLearningQueryKey({ path: { id: this.learningId() } }),
				}),
				this.queryClient.invalidateQueries({ queryKey: listInboxItemsQueryKey() }),
			]);
		},
		onError: (err: ApiError) => {
			this.error = err;
		},
	}));

	flagging = $derived(this.flagMut.isPending);

	submit = () => {
		if (this.flagging) {
			return;
		}
		const attributes = { rationale: this.rationale.trim(), proposedBody: this.proposedBody.trim() };
		this.flagMut.mutate({ path: { id: this.learningId() }, body: { attributes } });
	};
}
