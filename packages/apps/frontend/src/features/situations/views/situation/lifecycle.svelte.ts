import { Context } from "runed";
import { createMutation, useQueryClient } from "@tanstack/svelte-query";
import { goto } from "$app/navigation";
import { toast } from "svelte-sonner";
import {
	clearSituationHoldMutation,
	clearSituationMuteMutation,
	closeSituationMutation,
	type ApiError,
	getSituationQueryKey,
	listSituationsQueryKey,
	mergeSituationMutation,
	raiseSituationMutation,
	type SetSituationMuteAttributes,
	setSituationHoldMutation,
	setSituationMuteMutation,
	startSituationInvestigationMutation,
} from "$lib/api";
import { situationHref } from "$features/situations/lib/routes";
import { useSituationController } from "./controller.svelte";

export type MuteReason = SetSituationMuteAttributes["reason"];

/** Lifecycle actions available in the loaded situation's state. */
export type SituationActions = {
	raise: boolean;
	startInvestigation: boolean;
	mute: boolean;
	merge: boolean;
	keepOpen: boolean;
	release: boolean;
	unmute: boolean;
	close: boolean;
};

/** The situation's lifecycle actions, their mutations and their dialogs. Any pending action disables the rest. */
export class SituationLifecycleController {
	private queryClient = useQueryClient();
	private situation = useSituationController();

	actions = $derived(this.getActions());
	declareIncidentPrimary = $derived(
		this.situation.stage === "raised" &&
			!this.actions.startInvestigation &&
			!this.situation.hasUnresolvedIncident
	);
	stateOutcomePrimary = $derived(
		this.situation.stage === "raised" &&
			!this.actions.startInvestigation &&
			this.situation.hasUnresolvedIncident
	);

	raiseMutation = createMutation(() => ({
		...raiseSituationMutation(),
		onSuccess: async (response, variables) => {
			await this.situation.applySituation(response.data);
			if (
				this.situation.situationId === variables.path.id &&
				response.data.attributes.investigationId
			) {
				await goto(this.situation.investigationHref);
			}
		},
		onError: (error) => this.notifyError("Could not raise the situation", error),
	}));

	startInvestigationMutation = createMutation(() => ({
		...startSituationInvestigationMutation(),
		onSuccess: async (response, variables) => {
			await this.situation.applySituation(response.data);
			if (this.situation.situationId === variables.path.id) {
				await goto(this.situation.investigationHref);
			}
		},
		onError: (error) => this.notifyError("Could not start the investigation", error),
	}));

	muteMutation = createMutation(() => ({
		...setSituationMuteMutation(),
		onSuccess: async (response) => {
			this.muteDialogOpen = false;
			await this.situation.applySituation(response.data);
		},
		onError: (error) => this.notifyError("Could not mute the situation", error),
	}));

	unmuteMutation = createMutation(() => ({
		...clearSituationMuteMutation(),
		onSuccess: (response) => this.situation.applySituation(response.data),
		onError: (error) => this.notifyError("Could not unmute the situation", error),
	}));

	holdMutation = createMutation(() => ({
		...setSituationHoldMutation(),
		onSuccess: (response) => this.situation.applySituation(response.data),
		onError: (error) => this.notifyError("Could not keep the situation open", error),
	}));

	releaseMutation = createMutation(() => ({
		...clearSituationHoldMutation(),
		onSuccess: (response) => this.situation.applySituation(response.data),
		onError: (error) => this.notifyError("Could not release the hold", error),
	}));

	closeMutation = createMutation(() => ({
		...closeSituationMutation(),
		onSuccess: async (response) => {
			this.closeDialogOpen = false;
			await this.situation.applySituation(response.data);
		},
		onError: (error) => this.notifyError("Could not close the situation", error),
	}));

	mergeMutation = createMutation(() => ({
		...mergeSituationMutation(),
		onSuccess: async (response, variables) => {
			this.mergeDialogOpen = false;
			const sourceId = variables.path.id;
			const targetId = response.data.id;
			await Promise.all([
				// The ID-less key matches both situations: this page caches the source under its URL value, and
				// other pages cache a situation under its UUID.
				this.queryClient.invalidateQueries({
					queryKey: getSituationQueryKey({} as Parameters<typeof getSituationQueryKey>[0]),
				}),
				this.queryClient.invalidateQueries({ queryKey: listSituationsQueryKey() }),
			]);
			if (this.situation.situationId === sourceId) {
				await goto(situationHref(targetId));
			}
		},
		onError: (error) => this.notifyError("Could not merge the situation", error),
	}));

	private mutations = $derived([
		this.raiseMutation,
		this.startInvestigationMutation,
		this.muteMutation,
		this.unmuteMutation,
		this.holdMutation,
		this.releaseMutation,
		this.closeMutation,
		this.mergeMutation,
	]);
	actionPending = $derived(this.mutations.some((mutation) => mutation.isPending));
	startPending = $derived(this.startInvestigationMutation.isPending);

	muteDialogOpen = $state(false);
	muteReason = $state<MuteReason>("not_noteworthy");
	mergeDialogOpen = $state(false);
	mergeTargetId = $state<string>();
	closeDialogOpen = $state(false);

	raise = () => {
		const id = this.situation.situationId;
		if (!id) {
			return;
		}
		this.raiseMutation.mutate({ path: { id } });
	};

	/** Starts the missing investigation; a candidate stays a candidate. */
	startInvestigation = () => {
		const id = this.situation.situationId;
		if (!id) {
			return;
		}
		this.startInvestigationMutation.mutate({ path: { id } });
	};

	openMuteDialog = () => {
		this.muteReason = "not_noteworthy";
		this.muteDialogOpen = true;
	};

	setMuteReason = (reason: string) => {
		this.muteReason = reason as MuteReason;
	};

	submitMute = () => {
		const id = this.situation.situationId;
		if (!id) {
			return;
		}
		this.muteMutation.mutate({ path: { id }, body: { attributes: { reason: this.muteReason } } });
	};

	unmute = () => {
		const id = this.situation.situationId;
		if (!id) {
			return;
		}
		this.unmuteMutation.mutate({ path: { id } });
	};

	/** Holds the situation open for the server's default length. */
	keepOpen = () => {
		const id = this.situation.situationId;
		if (!id) {
			return;
		}
		this.holdMutation.mutate({ path: { id }, body: { attributes: {} } });
	};

	release = () => {
		const id = this.situation.situationId;
		if (!id) {
			return;
		}
		this.releaseMutation.mutate({ path: { id } });
	};

	openCloseDialog = () => {
		this.closeDialogOpen = true;
	};

	confirmClose = () => {
		const id = this.situation.situationId;
		if (!id) {
			return;
		}
		this.closeMutation.mutate({ path: { id }, body: { attributes: {} } });
	};

	openMergeDialog = () => {
		this.mergeTargetId = undefined;
		this.mergeDialogOpen = true;
	};

	setMergeTarget = (id: string) => {
		this.mergeTargetId = id;
	};

	submitMerge = () => {
		const id = this.situation.situationId;
		const targetId = this.mergeTargetId;
		if (!id || !targetId) {
			return;
		}
		this.mergeMutation.mutate({ path: { id }, body: { attributes: { targetId } } });
	};

	private notifyError(title: string, error: ApiError) {
		toast.error(title, { description: error.detail });
	}

	private getActions(): SituationActions {
		const attributes = this.situation.situation?.attributes;
		const stage = this.situation.stage;
		const open = !!attributes && stage !== "closed";
		const muted = open && !!attributes?.mutedAt;
		const active = open && !muted;
		const raised = stage === "raised";
		const held = !!this.situation.holdUntil;

		return {
			raise: active && !raised,
			startInvestigation: active && !this.situation.investigationId,
			mute: active,
			merge: active,
			keepOpen: active && raised && !held,
			release: active && raised && held,
			unmute: muted,
			close: open,
		};
	}
}

const ctx = new Context<SituationLifecycleController>("SituationLifecycleController");
export const initSituationLifecycleController = () => ctx.set(new SituationLifecycleController());
export const useSituationLifecycleController = () => ctx.get();
