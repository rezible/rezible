import {
	addEnvironmentAliasMutation,
	archiveEnvironmentMutation,
	createEnvironmentMutation,
	listEnvironmentsOptions,
	listEnvironmentsQueryKey,
	removeEnvironmentAliasMutation,
	updateEnvironmentMutation,
	type ApiError,
	type Environment,
	type EnvironmentAlias,
} from "$lib/api";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context, watch } from "runed";
import { toast } from "svelte-sonner";

import { normalizeReportedValue, sortEnvironments } from "$features/settings/lib/environments";
import { SettingsDraft, SettingsDraftList } from "$features/settings/lib/settings-draft.svelte";
import { useUserSessionState } from "$lib/user-session.svelte";

type NewEnvironment = { displayName: string; alias: string; isProduction: boolean };

const emptyNewEnvironment: NewEnvironment = { displayName: "", alias: "", isProduction: false };

export class EnvironmentsSettingsController {
	session = useUserSessionState();
	private queryClient = useQueryClient();

	environmentsQuery = createQuery(() => listEnvironmentsOptions());

	environments = new SettingsDraftList<Environment>();
	// Saved values order the list, so a row does not move while it is being edited.
	environmentRows = $derived(sortEnvironments(this.environments.savedItems));

	canEdit = $derived(this.session.isAdmin);
	saveError = $state<ApiError>();

	editingId = $state<string>();
	adding = $state(false);
	newEnvironment = new SettingsDraft<NewEnvironment>(emptyNewEnvironment);
	// The suggested alias follows the display name until it is edited.
	private aliasEdited = $state(false);
	newAlias = $derived(normalizeReportedValue(this.newEnvironment.value.alias));

	// The alias being typed for the environment in the editor.
	aliasInput = $state("");
	aliasInputValue = $derived(normalizeReportedValue(this.aliasInput));
	// Saved environments, read from the query rather than the drafts, so changing an alias or a segment
	// keeps unsaved edits.
	private savedById = $derived.by(() => {
		const environments = new Map<string, Environment>();
		for (const environment of this.environmentsQuery.data?.data ?? []) {
			environments.set(environment.id, environment);
		}
		return environments;
	});

	constructor() {
		watch(
			() => this.environmentsQuery.data?.data,
			(environments) => {
				if (environments) {
					this.environments.receive(environments);
				}
			}
		);
	}

	private async invalidateEnvironments() {
		await this.queryClient.invalidateQueries({ queryKey: listEnvironmentsQueryKey() });
	}

	private onSaved = async () => {
		this.saveError = undefined;
		toast.success("Settings saved.");
		await this.invalidateEnvironments();
	};

	private onError = (err: ApiError) => {
		this.saveError = err;
	};

	private createMut = createMutation(() => ({
		...createEnvironmentMutation(),
		onSuccess: async ({ data }) => {
			this.environments.accept(data);
			this.closeNew();
			await this.onSaved();
		},
		onError: this.onError,
	}));

	private updateMut = createMutation(() => ({
		...updateEnvironmentMutation(),
		onSuccess: async ({ data }) => {
			this.environments.accept(data);
			this.editingId = undefined;
			await this.onSaved();
		},
		onError: this.onError,
	}));

	archiveOpen = $state(false);
	// The environment whose archiving waits for confirmation, kept until the dialog has animated closed.
	archiveCandidate = $state<Environment>();
	archiveCandidateName = $derived(this.archiveCandidate?.attributes.displayName ?? "");
	archiveError = $state<ApiError>();

	private archiveMut = createMutation(() => ({
		...archiveEnvironmentMutation(),
		onSuccess: async () => {
			this.editingId = undefined;
			this.archiveOpen = false;
			await this.onSaved();
		},
		onError: (err: ApiError) => {
			this.archiveError = err;
		},
	}));

	private addAliasMut = createMutation(() => ({
		...addEnvironmentAliasMutation(),
		onSuccess: async () => {
			this.aliasInput = "";
			await this.onSaved();
		},
		onError: this.onError,
	}));

	private removeAliasMut = createMutation(() => ({
		...removeEnvironmentAliasMutation(),
		onSuccess: this.onSaved,
		onError: this.onError,
	}));

	saving = $derived(
		this.createMut.isPending ||
			this.updateMut.isPending ||
			this.archiveMut.isPending ||
			this.addAliasMut.isPending ||
			this.removeAliasMut.isPending
	);
	archiving = $derived(this.archiveMut.isPending);

	openNew = () => {
		this.closeEditor();
		this.adding = true;
	};

	closeNew = () => {
		this.newEnvironment.accept(emptyNewEnvironment);
		this.aliasEdited = false;
		this.adding = false;
	};

	setNewDisplayName = (displayName: string) => {
		this.newEnvironment.value.displayName = displayName;
		if (!this.aliasEdited) {
			this.newEnvironment.value.alias = normalizeReportedValue(displayName);
		}
	};

	setNewAlias = (alias: string) => {
		this.aliasEdited = true;
		this.newEnvironment.value.alias = alias;
	};

	create() {
		const displayName = this.newEnvironment.value.displayName.trim();
		if (this.saving || !this.canEdit || !displayName) {
			return;
		}

		const aliases: string[] = [];
		if (this.newAlias) {
			aliases.push(this.newAlias);
		}
		this.createMut.mutate({
			body: {
				attributes: {
					displayName,
					aliases,
					isProduction: this.newEnvironment.value.isProduction,
					watchMode: "passive",
				},
			},
		});
	}

	saved(environmentId: string) {
		return this.savedById.get(environmentId);
	}

	aliasesOf(environmentId: string): EnvironmentAlias[] {
		return this.saved(environmentId)?.attributes.aliases ?? [];
	}

	segmentsLabel(environmentId: string) {
		const count = this.saved(environmentId)?.attributes.segments.length ?? 0;
		if (count === 0) {
			return "";
		}
		if (count === 1) {
			return "1 segment";
		}
		return `${count} segments`;
	}

	aliasesLabel(environmentId: string) {
		const aliases = this.aliasesOf(environmentId);
		if (aliases.length === 0) {
			return "No aliases";
		}
		return aliases.map((alias) => alias.value).join(", ");
	}

	setWatched(environment: Environment, watched: boolean) {
		if (watched) {
			environment.attributes.watchMode = "watched";
		} else {
			environment.attributes.watchMode = "passive";
		}
	}

	addAlias = (environmentId: string) => {
		if (this.saving || !this.canEdit || !this.aliasInputValue) {
			return;
		}
		this.addAliasMut.mutate({
			path: { id: environmentId },
			body: { attributes: { value: this.aliasInputValue } },
		});
	};

	removeAlias = (alias: EnvironmentAlias) => {
		if (this.saving || !this.canEdit) {
			return;
		}
		this.removeAliasMut.mutate({ path: { id: alias.id } });
	};

	edit = (id: string) => {
		this.closeNew();
		this.closeEditor();
		this.aliasInput = "";
		this.editingId = id;
	};

	closeEditor = () => {
		if (this.editingId) {
			this.environments.get(this.editingId).cancel();
		}
		this.editingId = undefined;
	};

	update(environment: Environment) {
		if (this.saving || !this.canEdit) {
			return;
		}

		const attributes = environment.attributes;
		this.updateMut.mutate({
			path: { id: environment.id },
			body: {
				attributes: {
					displayName: attributes.displayName.trim(),
					isProduction: attributes.isProduction,
					watchMode: attributes.watchMode,
				},
			},
		});
	}

	requestArchive = (environment: Environment) => {
		this.archiveError = undefined;
		this.archiveCandidate = environment;
		this.archiveOpen = true;
	};

	cancelArchive = () => {
		if (this.archiving) {
			return;
		}
		this.archiveOpen = false;
	};

	// A dialog reopened for another environment before the close finished keeps its new environment.
	archiveDialogSettled = (open: boolean) => {
		if (!open && !this.archiveOpen) {
			this.archiveCandidate = undefined;
		}
	};

	confirmArchive = () => {
		if (this.saving || !this.canEdit || !this.archiveOpen || !this.archiveCandidate) {
			return;
		}
		this.archiveMut.mutate({ path: { id: this.archiveCandidate.id } });
	};
}

const ctx = new Context<EnvironmentsSettingsController>("EnvironmentsSettingsController");
export const initEnvironmentsSettingsController = () => ctx.set(new EnvironmentsSettingsController());
