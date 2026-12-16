import {
	createAutoWatchDefinitionMutation,
	getKnowledgeGraphEntityOptions,
	listEnvironmentsOptions,
	listIntegrationInstallationsOptions,
	listAutoWatchDefinitionsOptions,
	listAutoWatchDefinitionsQueryKey,
	setAutoWatchDefinitionEnabledMutation,
	setAutoWatchDefinitionModeMutation,
	updateAutoWatchDefinitionMutation,
	verifyAutoWatchDefinitionMutation,
	type ApiError,
	type Environment,
	type IntegrationInstallation,
	type AutoWatchDefinition,
	type WatchScope,
} from "$lib/api";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context, type Getter } from "runed";
import { toast } from "svelte-sonner";

import {
	checkFromForm,
	emptyWatchForm,
	watchFormFromDefinition,
	type WatchForm,
} from "$features/system/lib/watches/watches";
import { useUserSessionState } from "$lib/user-session.svelte";

export type EntitySourceView = {
	id: string;
	integration: string;
	name?: string;
	lastObservedAt?: string;
};

// The capability of installations that can read watch metrics.
const watchMetricsCapability = "watch_metrics";

export class EntityViewController {
	session = useUserSessionState();
	private queryClient = useQueryClient();

	// Queries read their options while the class initialises, before the constructor assigns the getter.
	private idFn = $state.raw<Getter<string>>(() => "");
	entityId = $derived.by(() => this.idFn());

	constructor(idFn: Getter<string>) {
		this.idFn = idFn;
	}

	private entityQuery = createQuery(() => getKnowledgeGraphEntityOptions({ path: { id: this.entityId } }));
	private entity = $derived(this.entityQuery.data?.data.attributes);
	entityName = $derived(this.entity?.displayName ?? "Entity");
	loaded = $derived(this.entity !== undefined);
	description = $derived(this.entity?.state.description ?? "");
	kind = $derived(this.entity?.kind ?? "");
	lastObservedAt = $derived(this.entity?.lastObservedAt);
	recordedAt = $derived(this.entity?.createdAt);
	parentName = $derived.by(() => {
		const parentId = this.entity?.parentId;
		if (!parentId) {
			return undefined;
		}
		const parent = this.entity?.ancestors?.find((ancestor) => ancestor.id === parentId);
		return parent?.displayName;
	});
	/** The integrations that report the entity, under the name each knows it by. */
	sources = $derived.by(() => {
		const sources: EntitySourceView[] = [];
		for (const alias of this.entity?.aliases ?? []) {
			sources.push({
				id: alias.id,
				integration: alias.integrationDisplayName ?? alias.provider ?? "Unknown source",
				name: alias.name,
				lastObservedAt: alias.attributes.lastObservedAt,
			});
		}
		return sources;
	});

	// The definitions scoped to the entity.
	definitionsQuery = createQuery(() =>
		listAutoWatchDefinitionsOptions({ query: { entityId: this.entityId } })
	);
	definitions = $derived(this.definitionsQuery.data?.data ?? []);
	// The server's read cost of a watch, the same for every watch, shown before one is saved.
	readEstimate = $derived(this.definitionsQuery.data?.readEstimate);

	private environmentsQuery = createQuery(() => listEnvironmentsOptions());
	// Only a watched environment can run watches.
	watchedEnvironments = $derived.by(() => {
		const environments: Environment[] = [];
		for (const environment of this.environmentsQuery.data?.data ?? []) {
			if (environment.attributes.watchMode === "watched") {
				environments.push(environment);
			}
		}
		return environments;
	});

	environmentName = (id: string | undefined): string => {
		if (!id) {
			return "Any environment";
		}
		const environment = this.environmentsQuery.data?.data.find((candidate) => candidate.id === id);
		return environment?.attributes.displayName ?? "Environment";
	};

	private installationsQuery = createQuery(() => listIntegrationInstallationsOptions());
	metricInstallations = $derived.by(() => {
		const installations: IntegrationInstallation[] = [];
		for (const installation of this.installationsQuery.data?.data ?? []) {
			if (installation.attributes.capabilities.includes(watchMetricsCapability)) {
				installations.push(installation);
			}
		}
		return installations;
	});

	canEdit = $derived(this.session.isAdmin);

	// The watch being edited, "new" while adding one, or undefined.
	editingId = $state<string>();
	// The scope of the watch being edited, which an edit keeps.
	private editingScope = $state<WatchScope>();
	form = $state<WatchForm>(emptyWatchForm());
	saveError = $state<ApiError>();
	verifyError = $state<ApiError>();
	isNew = $derived(this.editingId === "new");

	private async invalidateWatches() {
		await this.queryClient.invalidateQueries({
			queryKey: listAutoWatchDefinitionsQueryKey({ query: { entityId: this.entityId } }),
		});
	}

	private onSaved = async (saved: AutoWatchDefinition) => {
		this.saveError = undefined;
		this.editingId = undefined;
		if (saved.attributes.verifiedAt) {
			toast.success("Watch saved and verified.");
		} else {
			toast.warning("Watch saved, but its definition did not verify. It reads nothing until it does.");
		}
		await this.invalidateWatches();
	};

	private createMut = createMutation(() => ({
		...createAutoWatchDefinitionMutation(),
		onSuccess: async ({ data }) => {
			await this.onSaved(data);
		},
		onError: (err: ApiError) => {
			this.saveError = err;
		},
	}));

	private updateMut = createMutation(() => ({
		...updateAutoWatchDefinitionMutation(),
		onSuccess: async ({ data }) => {
			await this.onSaved(data);
		},
		onError: (err: ApiError) => {
			this.saveError = err;
		},
	}));

	private verifyMut = createMutation(() => ({
		...verifyAutoWatchDefinitionMutation(),
		onSuccess: async () => {
			this.verifyError = undefined;
			await this.invalidateWatches();
		},
		onError: (err: ApiError) => {
			this.verifyError = err;
		},
	}));

	private modeMut = createMutation(() => ({
		...setAutoWatchDefinitionModeMutation(),
		onSuccess: async ({ data }) => {
			this.verifyError = undefined;
			await this.invalidateWatches();
			if (data.attributes.mode === "notices_enabled") {
				toast.success("Notices enabled. New deployments' confirmed regressions open situations.");
			}
		},
		onError: (err: ApiError) => {
			this.verifyError = err;
		},
	}));

	private enabledMut = createMutation(() => ({
		...setAutoWatchDefinitionEnabledMutation(),
		onSuccess: async () => {
			this.verifyError = undefined;
			await this.invalidateWatches();
		},
		onError: (err: ApiError) => {
			this.verifyError = err;
		},
	}));

	saving = $derived(this.createMut.isPending || this.updateMut.isPending);
	verifyingId = $derived(this.verifyMut.isPending ? this.verifyMut.variables?.path.id : undefined);
	settingModeId = $derived(this.modeMut.isPending ? this.modeMut.variables?.path.id : undefined);
	settingEnabledId = $derived(this.enabledMut.isPending ? this.enabledMut.variables?.path.id : undefined);

	openNew = () => {
		const form = emptyWatchForm();
		form.environmentId = this.watchedEnvironments[0]?.id ?? "";
		form.integrationId = this.metricInstallations[0]?.id ?? "";
		this.form = form;
		this.saveError = undefined;
		this.editingId = "new";
	};

	openEdit = (definition: AutoWatchDefinition) => {
		this.form = watchFormFromDefinition(definition);
		this.editingScope = definition.attributes.scope;
		this.saveError = undefined;
		this.editingId = definition.id;
	};

	cancelEdit = () => {
		this.editingId = undefined;
		this.saveError = undefined;
	};

	save = () => {
		const check = checkFromForm(this.form);
		const title = this.form.title.trim();
		const reasoning = this.form.reasoning.trim();
		if (this.isNew) {
			this.createMut.mutate({
				body: {
					attributes: {
						title,
						reasoning,
						scope: { environmentId: this.form.environmentId, entityId: this.entityId },
						check,
					},
				},
			});
			return;
		}
		if (!this.editingId || !this.editingScope) {
			return;
		}
		this.updateMut.mutate({
			path: { id: this.editingId },
			body: {
				attributes: {
					title,
					reasoning,
					scope: this.editingScope,
					check,
				},
			},
		});
	};

	verify = (definition: AutoWatchDefinition) => {
		this.verifyMut.mutate({ path: { id: definition.id } });
	};

	// Enabling notices is the admin's decision after reviewing the watch's shadow reports; the server refuses it
	// until the definition is verified.
	setMode = (definition: AutoWatchDefinition, mode: AutoWatchDefinition["attributes"]["mode"]) => {
		this.modeMut.mutate({ path: { id: definition.id }, body: { attributes: { mode } } });
	};

	// Enabling keeps the watch's mode; the server refuses it while its environment is archived.
	setEnabled = (definition: AutoWatchDefinition, enabled: boolean) => {
		this.enabledMut.mutate({ path: { id: definition.id }, body: { attributes: { enabled } } });
	};
}

const ctx = new Context<EntityViewController>("EntityViewController");
export const initEntityViewController = (idFn: Getter<string>) => ctx.set(new EntityViewController(idFn));
export const useEntityViewController = () => ctx.get();
