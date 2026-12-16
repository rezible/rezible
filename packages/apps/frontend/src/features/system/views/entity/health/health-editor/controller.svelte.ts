import {
	saveEntityHealthProfileMutation,
	verifyEntityHealthBindingMutation,
	type ApiError,
	type EntityHealthBindingPreview,
	type EntityHealthCheck,
	type EntityHealthProfileView,
	type SaveEntityHealthCheckInput,
} from "$lib/api";
import { createMutation } from "@tanstack/svelte-query";
import { Context, watch } from "runed";

import {
	bindingState,
	costEstimate,
	draftBindingKey,
	draftFromCheck,
	draftsMatchProfile,
	emptyCheckDraft,
	enablementBlockers,
	needsConfirmation,
	parseRule,
	pollingLimitBlocker,
	previewBindingKey,
	readFromDraft,
	saveCheckInput,
	saveInterruptsHealth,
	type BindingState,
	type HealthCheckDraft,
} from "$features/system/lib/health/health";

import type { EntityHealthController } from "../controller.svelte";

type CheckPreview = {
	preview: EntityHealthBindingPreview;
	confirmed: boolean;
};

/** What saving one drafted check needs, for the check's form to show. */
type DraftState = {
	saved?: EntityHealthCheck;
	invalidation?: EntityHealthCheck["invalidation"];
	binding: BindingState;
	needsConfirmation: boolean;
	// A preview of the draft's binding as it is now; an edit to the binding discards it.
	preview?: EntityHealthBindingPreview;
	confirmed: boolean;
	ruleError?: string;
};

// The editor of an entity's health profile in one environment, from the profile as it was loaded.
export class HealthEditorController {
	private health: EntityHealthController;

	view = $state<EntityHealthProfileView>(null!);
	drafts = $state<HealthCheckDraft[]>([]);
	enabled = $state(false);
	private previews = $state<Record<string, CheckPreview>>({});
	private newCheckCount = 0;

	constructor(health: EntityHealthController, view: EntityHealthProfileView) {
		this.health = health;
		this.reset(view);
		// Installations may load after the editor opens; a check without one takes the first.
		watch(
			() => this.health.metricInstallations,
			(installations) => {
				this.defaultInstallations(installations[0]?.id);
			}
		);
	}

	private defaultInstallations(integrationId: string | undefined) {
		if (!integrationId) {
			return;
		}
		for (const draft of this.drafts) {
			if (draft.integrationId === "") {
				draft.integrationId = integrationId;
			}
		}
	}

	/** Starts again from the profile as loaded now, discarding every edit and preview. */
	reset(view: EntityHealthProfileView) {
		this.view = view;
		const drafts: HealthCheckDraft[] = [];
		for (const check of view.profile?.checks ?? []) {
			drafts.push(draftFromCheck(check));
		}
		if (drafts.length === 0) {
			drafts.push(this.newDraft());
		}
		this.drafts = drafts;
		this.enabled = view.profile?.enabled ?? false;
		this.previews = {};
		this.saveError = undefined;
		this.versionConflict = false;
		this.interruptionOpen = false;
	}

	private newDraft(): HealthCheckDraft {
		this.newCheckCount += 1;
		const draft = emptyCheckDraft(`new-${this.newCheckCount}`);
		draft.integrationId = this.health.metricInstallations[0]?.id ?? "";
		return draft;
	}

	isNew = $derived(this.view.profile === undefined);
	version = $derived(this.view.version);

	private savedChecks = $derived.by(() => {
		const saved = new Map<string, EntityHealthCheck>();
		for (const check of this.view.profile?.checks ?? []) {
			saved.set(check.id, check);
		}
		return saved;
	});

	private invalidations = $derived.by(() => {
		const invalid = new Map<string, EntityHealthCheck["invalidation"]>();
		for (const binding of this.view.eligibility.invalidBindings) {
			invalid.set(binding.checkId, binding.invalidation);
		}
		return invalid;
	});

	draftStates = $derived.by(() => {
		const states: Record<string, DraftState> = {};
		for (const draft of this.drafts) {
			const saved = draft.id ? this.savedChecks.get(draft.id) : undefined;
			const invalidation = draft.id ? this.invalidations.get(draft.id) : undefined;
			const stored = this.previews[draft.key];
			let preview: EntityHealthBindingPreview | undefined;
			let confirmed = false;
			if (stored && previewBindingKey(stored.preview) === draftBindingKey(draft)) {
				preview = stored.preview;
				confirmed = stored.confirmed;
			}
			const rule = parseRule(draft);
			const binding = bindingState(draft, saved, invalidation !== undefined);
			states[draft.key] = {
				saved,
				invalidation,
				binding,
				needsConfirmation: needsConfirmation(binding, this.enabled),
				preview,
				confirmed,
				ruleError: "error" in rule ? rule.error : undefined,
			};
		}
		return states;
	});

	cost = $derived(costEstimate(this.view.cost, this.drafts.length));
	enablementBlockers = $derived(enablementBlockers(this.view.eligibility, this.drafts.length));
	// Whether the drafted checks exceed the organization's limit, which a blocker then states instead.
	overPollingLimit = $derived(pollingLimitBlocker(this.view.eligibility, this.drafts.length) !== undefined);

	/** Why the drafted checks cannot be saved yet, or none. */
	saveBlockers = $derived.by(() => {
		const blockers: string[] = [];
		for (const draft of this.drafts) {
			const state = this.draftStates[draft.key];
			const name = draft.name.trim() || "A new check";
			if (draft.name.trim() === "") {
				blockers.push("Name every check.");
			}
			if (state.ruleError) {
				blockers.push(`${name}: ${state.ruleError}`);
			}
			if (state.needsConfirmation && !state.confirmed) {
				blockers.push(`${name}: preview its read and confirm the scope it isolates.`);
			}
		}
		return [...new Set(blockers)];
	});

	// The drafts match the stored profile, so the server would keep the version and current health.
	unchanged = $derived(
		draftsMatchProfile(this.view.profile, this.enabled, this.drafts, (draft) => {
			// Only an invalid binding is verified again on save, when it is to poll or its scope was confirmed.
			const state = this.draftStates[draft.key];
			return state.binding === "invalid" && (state.needsConfirmation || state.confirmed);
		})
	);

	canSave = $derived.by(() => {
		if (this.unchanged) {
			return false;
		}
		if (this.saveBlockers.length > 0) {
			return false;
		}
		return !this.enabled || this.enablementBlockers.length === 0;
	});

	interrupts = $derived(saveInterruptsHealth(this.view, this.enabled));
	// Whether any check has evidence counting now, which the save would discard.
	resetsCurrentHealth = $derived.by(() => {
		const covered = this.health.health?.covered ?? 0;
		return this.view.profile !== undefined && covered > 0;
	});
	nextVersion = $derived(this.view.version + 1);

	addCheck = () => {
		this.drafts.push(this.newDraft());
	};

	removeCheck = (key: string) => {
		const index = this.drafts.findIndex((draft) => draft.key === key);
		if (index >= 0) {
			this.drafts.splice(index, 1);
		}
		delete this.previews[key];
	};

	setConfirmed = (key: string, confirmed: boolean) => {
		const stored = this.previews[key];
		if (stored) {
			stored.confirmed = confirmed;
		}
	};

	previewError = $state<ApiError>();
	previewErrorKey = $state<string>();

	private previewMut = createMutation(() => ({
		...verifyEntityHealthBindingMutation(),
		onError: (err: ApiError) => {
			this.previewError = err;
		},
	}));
	// One preview runs at a time, so its spinner and error belong to one check.
	previewingKey = $state<string>();
	previewBusy = $derived(this.previewMut.isPending);

	preview = (draft: HealthCheckDraft) => {
		if (this.previewBusy) {
			return;
		}
		const key = draft.key;
		this.previewError = undefined;
		this.previewErrorKey = key;
		this.previewingKey = key;
		delete this.previews[key];
		const attributes = {
			environmentId: this.view.environmentId,
			integrationId: draft.integrationId,
			read: readFromDraft(draft),
			segmentId: draft.segmentId || undefined,
		};
		this.previewMut.mutate(
			{ path: { id: this.view.entityId }, body: { attributes } },
			{
				onSuccess: ({ data }) => {
					this.previews[key] = { preview: data, confirmed: false };
				},
				onSettled: () => {
					this.previewingKey = undefined;
				},
			}
		);
	};

	saveError = $state<ApiError>();
	// The profile changed since the editor loaded it; saving needs a reload.
	versionConflict = $state(false);
	interruptionOpen = $state(false);

	private saveMut = createMutation(() => ({
		...saveEntityHealthProfileMutation(),
		onSuccess: async ({ data }) => {
			this.interruptionOpen = false;
			let notice = { title: "Health profile saved", detail: "Its checks do not poll." };
			if (this.enabled) {
				notice.detail = "Each check takes its first sample after one full polling window.";
			}
			// The server keeps the version when a save changes nothing.
			if (data.version === this.view.version) {
				notice = { title: "Nothing changed", detail: `Version ${data.version} kept.` };
			}
			await this.health.invalidateHealth();
			this.health.onSaved(notice);
		},
		onError: async (err: ApiError) => {
			this.interruptionOpen = false;
			await this.onSaveError(err);
		},
	}));
	saving = $derived(this.saveMut.isPending);

	private async onSaveError(err: ApiError) {
		if (err.code !== "conflict") {
			this.saveError = err;
			return;
		}
		// A conflict is a stale version only when the profile moved on; otherwise it is the save's own refusal.
		const current = await this.health.refetchProfile();
		if (current !== undefined && current !== this.view.version) {
			this.versionConflict = true;
			return;
		}
		this.saveError = err;
	}

	/** Saves straight away, or first shows how saving interrupts current health. */
	requestSave = () => {
		if (!this.canSave) {
			return;
		}
		this.saveError = undefined;
		if (this.interrupts) {
			this.interruptionOpen = true;
			return;
		}
		this.save();
	};

	save = () => {
		const checks: SaveEntityHealthCheckInput[] = [];
		for (const draft of this.drafts) {
			const rule = parseRule(draft);
			if ("error" in rule) {
				return;
			}
			const state = this.draftStates[draft.key];
			let confirmedPreview: EntityHealthBindingPreview | undefined;
			if (state.confirmed) {
				confirmedPreview = state.preview;
			}
			checks.push(saveCheckInput(draft, rule, state.saved, confirmedPreview));
		}
		this.saveMut.mutate({
			path: { id: this.view.entityId },
			body: {
				attributes: {
					environmentId: this.view.environmentId,
					expectedVersion: this.view.version,
					enabled: this.enabled,
					checks,
				},
			},
		});
	};

	reload = () => {
		const view = this.health.profileView;
		if (view) {
			this.reset(view);
		}
	};
}

const ctx = new Context<HealthEditorController>("HealthEditorController");
export const initHealthEditorController = (health: EntityHealthController, view: EntityHealthProfileView) =>
	ctx.set(new HealthEditorController(health, view));
export const useHealthEditorController = () => ctx.get();
