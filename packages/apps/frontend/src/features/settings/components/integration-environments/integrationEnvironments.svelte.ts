import {
	addEnvironmentAliasMutation,
	addEnvironmentSegmentAliasMutation,
	createEnvironmentMutation,
	createEnvironmentSegmentMutation,
	getIntegrationEnvironmentSettingsOptions,
	getIntegrationEnvironmentSettingsQueryKey,
	listEnvironmentsOptions,
	listEnvironmentsQueryKey,
	setIntegrationDefaultEnvironmentMutation,
	type ApiError,
	type Environment,
	type IntegrationEnvironmentSettings,
	type UnresolvedEnvironmentAlias,
} from "$lib/api";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { formatDistanceToNow } from "date-fns";
import { watch } from "runed";
import { toast } from "svelte-sonner";

import { segmentRows, sortEnvironments, unresolvedResolution } from "$features/settings/lib/environments";
import { SettingsDraft } from "$features/settings/lib/settings-draft.svelte";

// The select value for no default environment.
export const noDefaultOption = "";
// The select value that creates a new environment, or a new top-level segment, with the unresolved value as its
// alias.
export const newEnvironmentOption = "new";

type DefaultDraft = { environmentId: string };
// environmentId is set for a segment value: target is then a segment of that environment.
type AliasDraft = { value: string; environmentId: string | null; target: string; displayName: string };

const emptyAlias: AliasDraft = { value: "", environmentId: null, target: "", displayName: "" };

export class IntegrationEnvironmentsController {
	private queryClient = useQueryClient();
	private installationId: () => string;

	environmentsQuery = createQuery(() => listEnvironmentsOptions());
	settingsQuery: ReturnType<typeof this.createSettingsQuery>;

	environments = $derived(sortEnvironments(this.environmentsQuery.data?.data ?? []));
	unresolved = $derived(this.settings?.unresolved ?? []);
	unresolvedEvents = $derived(this.settings?.unresolvedEvents ?? 0);
	unresolvedTotal = $derived.by(() => {
		const events = this.unresolvedEvents === 1 ? "1 event" : `${this.unresolvedEvents} events`;
		return `${events} in total resolved to no environment.`;
	});
	error = $state<ApiError>();

	defaultDraft = new SettingsDraft<DefaultDraft>({ environmentId: noDefaultOption });

	// The unresolved value being added as an alias, to an existing environment or a new one.
	aliasDraft = new SettingsDraft<AliasDraft>(emptyAlias);
	addingAlias = $state(false);
	aliasCreates = $derived(this.aliasDraft.value.target === newEnvironmentOption);
	// The environment a segment value is being added to; undefined for an environment value.
	aliasEnvironment = $derived(this.environmentById(this.aliasDraft.value.environmentId));
	aliasSegments = $derived(segmentRows(this.aliasEnvironment?.attributes.segments ?? []));
	aliasComplete = $derived.by(() => {
		const draft = this.aliasDraft.value;
		if (draft.target === "") {
			return false;
		}
		if (this.aliasCreates) {
			return draft.displayName.trim() !== "";
		}
		return true;
	});

	constructor(installationId: () => string) {
		this.installationId = installationId;
		// Created after the getter is assigned: the query reads it as soon as it is created.
		this.settingsQuery = this.createSettingsQuery();

		watch(
			() => this.settings?.defaultEnvironmentId,
			(environmentId) => {
				this.defaultDraft.receive({ environmentId: environmentId ?? noDefaultOption });
			}
		);
	}

	// A getter, not a field: the query is created in the constructor, after the field initializers run.
	private get settings() {
		return this.settingsQuery.data?.data;
	}

	private createSettingsQuery() {
		return createQuery(() =>
			getIntegrationEnvironmentSettingsOptions({ path: { id: this.installationId() } })
		);
	}

	private settingsQueryKey() {
		return getIntegrationEnvironmentSettingsQueryKey({ path: { id: this.installationId() } });
	}

	private onSettingsSaved = (settings: IntegrationEnvironmentSettings) => {
		this.error = undefined;
		this.queryClient.setQueryData(this.settingsQueryKey(), { data: settings });
		toast.success("Settings saved.");
	};

	// Adding an alias resolves unresolved values of every integration, so both lists are read again.
	private onAliasSaved = async () => {
		this.error = undefined;
		this.closeAlias();
		toast.success("Settings saved.");
		await Promise.all([
			this.queryClient.invalidateQueries({ queryKey: this.settingsQueryKey() }),
			this.queryClient.invalidateQueries({ queryKey: listEnvironmentsQueryKey() }),
		]);
	};

	private onError = (err: ApiError) => {
		this.error = err;
	};

	private setDefaultMut = createMutation(() => ({
		...setIntegrationDefaultEnvironmentMutation(),
		onSuccess: ({ data }) => {
			this.defaultDraft.accept({ environmentId: data.defaultEnvironmentId ?? noDefaultOption });
			this.onSettingsSaved(data);
		},
		onError: this.onError,
	}));

	private addAliasMut = createMutation(() => ({
		...addEnvironmentAliasMutation(),
		onSuccess: this.onAliasSaved,
		onError: this.onError,
	}));

	private createEnvironmentMut = createMutation(() => ({
		...createEnvironmentMutation(),
		onSuccess: this.onAliasSaved,
		onError: this.onError,
	}));

	private addSegmentAliasMut = createMutation(() => ({
		...addEnvironmentSegmentAliasMutation(),
		onSuccess: this.onAliasSaved,
		onError: this.onError,
	}));

	private createSegmentMut = createMutation(() => ({
		...createEnvironmentSegmentMutation(),
		onSuccess: this.onAliasSaved,
		onError: this.onError,
	}));

	saving = $derived(
		this.setDefaultMut.isPending ||
			this.addAliasMut.isPending ||
			this.createEnvironmentMut.isPending ||
			this.addSegmentAliasMut.isPending ||
			this.createSegmentMut.isPending
	);

	private environmentById(id: string | null | undefined): Environment | undefined {
		if (!id) {
			return undefined;
		}
		return this.environments.find((environment) => environment.id === id);
	}

	unresolvedLabel(unresolved: UnresolvedEnvironmentAlias) {
		if (unresolved.sample.trim() === "") {
			return "No environment reported";
		}
		return unresolved.sample;
	}

	// Where a segment value was reported, as "Segment in Production"; undefined for an environment value.
	unresolvedScope(unresolved: UnresolvedEnvironmentAlias) {
		if (!unresolved.environmentId) {
			return undefined;
		}
		const environment = this.environmentById(unresolved.environmentId);
		return `Segment in ${environment?.attributes.displayName ?? "an environment"}`;
	}

	unresolvedSeen(unresolved: UnresolvedEnvironmentAlias) {
		const events = unresolved.count === 1 ? "1 event" : `${unresolved.count} events`;
		const lastSeen = formatDistanceToNow(new Date(unresolved.lastSeenAt), { addSuffix: true });
		return `${events}, last ${lastSeen}`;
	}

	unresolvedResolution(unresolved: UnresolvedEnvironmentAlias) {
		return unresolvedResolution(unresolved);
	}

	saveDefault = () => {
		if (this.saving) {
			return;
		}

		let environmentId: string | null = null;
		if (this.defaultDraft.value.environmentId !== noDefaultOption) {
			environmentId = this.defaultDraft.value.environmentId;
		}
		this.setDefaultMut.mutate({
			path: { id: this.installationId() },
			body: { attributes: { environmentId } },
		});
	};

	openAlias = (unresolved: UnresolvedEnvironmentAlias) => {
		this.aliasDraft.accept({
			...emptyAlias,
			value: unresolved.value,
			environmentId: unresolved.environmentId ?? null,
		});
		this.addingAlias = true;
	};

	closeAlias = () => {
		this.aliasDraft.accept(emptyAlias);
		this.addingAlias = false;
	};

	saveAlias = () => {
		if (this.saving || !this.aliasComplete) {
			return;
		}

		const draft = this.aliasDraft.value;
		if (draft.environmentId) {
			this.saveSegmentAlias(draft.environmentId);
			return;
		}
		if (this.aliasCreates) {
			this.createEnvironmentMut.mutate({
				body: {
					attributes: {
						displayName: draft.displayName.trim(),
						aliases: [draft.value],
						isProduction: false,
						watchMode: "passive",
					},
				},
			});
			return;
		}
		this.addAliasMut.mutate({
			path: { id: draft.target },
			body: { attributes: { value: draft.value } },
		});
	};

	private saveSegmentAlias(environmentId: string) {
		const draft = this.aliasDraft.value;
		if (this.aliasCreates) {
			this.createSegmentMut.mutate({
				path: { id: environmentId },
				body: { attributes: { displayName: draft.displayName.trim(), aliases: [draft.value] } },
			});
			return;
		}
		this.addSegmentAliasMut.mutate({
			path: { id: draft.target },
			body: { attributes: { value: draft.value } },
		});
	}
}
