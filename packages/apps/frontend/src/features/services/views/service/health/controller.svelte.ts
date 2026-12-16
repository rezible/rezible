import {
	getEntityHealthOptions,
	getEntityHealthProfileOptions,
	getEntityHealthProfileQueryKey,
	getEntityHealthQueryKey,
	listEntityHealthAssessmentsOptions,
	listEntityHealthAssessmentsQueryKey,
	listEnvironmentsOptions,
	listIntegrationInstallationsOptions,
	type Environment,
	type EnvironmentSegment,
	type IntegrationInstallation,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { useUserSessionState } from "$lib/user-session.svelte";
import { createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context, watch, type Getter } from "runed";
import { useSearchParams } from "runed/kit";
import { z } from "zod";

// The capability of installations that can read watch metrics, which health checks read too.
const watchMetricsCapability = "watch_metrics";

// Assessments a page of history shows.
const historyPageSize = 10;

// Current health is derived on every read; refetching keeps expiry and new samples visible on an open page.
const healthRefetchMs = 60_000;

type SavedNotice = { title: string; detail: string };

const paramsSchema = z.object({
	healthEnvironment: z.string().default("").catch(""),
});

/** The preferred environment to show first: a watched production one, then any watched one, then any. */
function defaultEnvironment(environments: Environment[]): Environment | undefined {
	const watched = environments.filter((environment) => environment.attributes.watchMode === "watched");
	const production = watched.find((environment) => environment.attributes.isProduction);
	if (production) {
		return production;
	}
	if (watched.length > 0) {
		return watched[0];
	}
	return environments[0];
}

export class EntityHealthController {
	private session = useUserSessionState();
	private queryClient = useQueryClient();
	private params = useSearchParams(paramsSchema, { noScroll: true });

	entityId = $state<string>(null!);
	entityName: string;

	constructor(entityIdFn: Getter<string>, entityNameFn: Getter<string>) {
		this.entityId = entityIdFn();
		this.entityName = $derived(entityNameFn());
		watch(entityIdFn, (id) => {
			this.entityId = id;
			this.openAssessmentId = undefined;
			this.savedNotice = undefined;
			this.closeEditor();
		});
		watch(
			() => this.environmentId,
			() => {
				this.openAssessmentId = undefined;
				this.savedNotice = undefined;
				this.closeEditor();
			},
			{ lazy: true }
		);
		watch(
			() => this.latestAssessments,
			(current, previous) => {
				if (previous && previous.scope === current.scope && previous.ids !== current.ids) {
					this.refreshHistory();
				}
			},
			{ lazy: true }
		);
	}

	canManage = $derived(this.session.isAdmin);

	environmentsQuery = createQuery(() => listEnvironmentsOptions());
	environments = $derived(this.environmentsQuery.data?.data ?? []);

	selectedEnvironment = $derived.by(() => {
		const requested = this.environments.find(
			(environment) => environment.id === this.params.healthEnvironment
		);
		if (requested) {
			return requested;
		}
		return defaultEnvironment(this.environments);
	});
	environmentId = $derived(this.selectedEnvironment?.id ?? "");
	environmentName = $derived(this.selectedEnvironment?.attributes.displayName ?? "Environment");
	segments: EnvironmentSegment[] = $derived(this.selectedEnvironment?.attributes.segments ?? []);

	selectEnvironment = (id: string) => {
		this.params.healthEnvironment = id;
	};

	segmentName = (id: string | undefined): string => {
		if (!id) {
			return "Whole environment";
		}
		const segment = this.segments.find((candidate) => candidate.id === id);
		return segment?.attributes.displayName ?? "Archived segment";
	};

	private installationsQuery = createQuery(() => ({
		...listIntegrationInstallationsOptions(),
		enabled: this.canManage,
	}));
	metricInstallations = $derived.by(() => {
		const installations: IntegrationInstallation[] = [];
		for (const installation of this.installationsQuery.data?.data ?? []) {
			if (installation.attributes.capabilities.includes(watchMetricsCapability)) {
				installations.push(installation);
			}
		}
		return installations;
	});

	installationsLoaded = $derived(this.installationsQuery.isSuccess);
	installationsError = $derived(this.installationsQuery.error ?? undefined);

	hasSegment = (id: string): boolean => {
		return this.segments.some((segment) => segment.id === id);
	};

	hasInstallation = (id: string): boolean => {
		return this.metricInstallations.some((installation) => installation.id === id);
	};

	retryInstallations = () => {
		this.installationsQuery.refetch();
	};

	private scope = $derived({ path: { id: this.entityId }, query: { environmentId: this.environmentId } });

	healthQuery = createQuery(() => ({
		...getEntityHealthOptions(this.scope),
		enabled: this.environmentId !== "",
		refetchInterval: healthRefetchMs,
	}));
	health = $derived(this.healthQuery.data?.data);

	// The scope of the loaded health and the latest assessment of each check. A change within the same scope means
	// a new sample was recorded, which history has not listed yet.
	private latestAssessments = $derived.by(() => {
		const ids: string[] = [];
		for (const status of this.health?.checks ?? []) {
			ids.push(status.latestId ?? "");
		}
		const scope = this.health ? `${this.health.entityId}/${this.health.environmentId}` : "";
		return { scope, ids: ids.join(",") };
	});

	// The query key holds the entity, environment and page. Without placeholder data, another scope's history is
	// never shown while this scope's loads; a new sample within the scope refetches in place.
	private historyPage = createPaginatedQuery({
		source: "local",
		resetWhen: () => [this.entityId, this.environmentId],
		keepPreviousQueryData: false,
		queryOptions: (pagination) => ({
			...listEntityHealthAssessmentsOptions({
				path: { id: this.entityId },
				query: {
					environmentId: this.environmentId,
					page: pagination.page,
					pageSize: historyPageSize,
				},
			}),
			enabled: this.environmentId !== "",
		}),
	});
	historyQuery = $derived(this.historyPage.query);
	historyPageNumber = $derived(this.historyPage.paginator.page);
	historyLastPage = $derived.by(() => {
		const total = this.historyQuery.data?.pagination.total ?? 0;
		return Math.max(1, Math.ceil(total / historyPageSize));
	});

	newerHistory = () => {
		this.historyPage.paginator.setPage(this.historyPageNumber - 1);
	};

	olderHistory = () => {
		this.historyPage.paginator.setPage(this.historyPageNumber + 1);
	};

	openAssessmentId = $state<string>();

	toggleAssessment = (id: string) => {
		if (this.openAssessmentId === id) {
			this.openAssessmentId = undefined;
			return;
		}
		this.openAssessmentId = id;
	};

	profileQuery = createQuery(() => ({
		...getEntityHealthProfileOptions(this.scope),
		enabled: this.canManage && this.environmentId !== "",
	}));

	profileView = $derived(this.profileQuery.data?.data);
	profileError = $derived(this.profileQuery.error ?? undefined);

	retryProfile = () => {
		this.profileQuery.refetch();
	};

	editing = $state(false);
	// The profile is refetched before the editor opens, so its eligibility and cost are current.
	openingEditor = $state(false);
	// What the last save did, shown until the editor opens again or the scope changes.
	savedNotice = $state<SavedNotice>();

	openEditor = async () => {
		if (this.openingEditor) {
			return;
		}
		this.savedNotice = undefined;
		this.openingEditor = true;
		const entityId = this.entityId;
		const environmentId = this.environmentId;
		const result = await this.profileQuery.refetch();
		this.openingEditor = false;
		// The editor opens on the profile it refetched; a change of entity or environment meanwhile cancels it.
		const scopeChanged = entityId !== this.entityId || environmentId !== this.environmentId;
		if (result.isSuccess && !scopeChanged) {
			this.editing = true;
		}
	};

	closeEditor = () => {
		this.editing = false;
	};

	/** Closes the editor after a save, saying what the save did. */
	onSaved(notice: SavedNotice) {
		this.savedNotice = notice;
		this.closeEditor();
	}

	dismissSavedNotice = () => {
		this.savedNotice = undefined;
	};

	/** Fetches the profile again, returning its version to save against, or undefined when it failed. */
	async refetchProfile(): Promise<number | undefined> {
		const result = await this.profileQuery.refetch();
		return result.data?.data.version;
	}

	private refreshHistory() {
		const path = { id: this.entityId };
		const query = { environmentId: this.environmentId };
		this.queryClient.invalidateQueries({
			queryKey: listEntityHealthAssessmentsQueryKey({ path, query }),
		});
	}

	async invalidateHealth() {
		const path = { id: this.entityId };
		const query = { environmentId: this.environmentId };
		await Promise.all([
			this.queryClient.invalidateQueries({ queryKey: getEntityHealthQueryKey({ path, query }) }),
			this.queryClient.invalidateQueries({ queryKey: getEntityHealthProfileQueryKey({ path, query }) }),
			this.queryClient.invalidateQueries({
				queryKey: listEntityHealthAssessmentsQueryKey({ path, query }),
			}),
		]);
	}
}

const ctx = new Context<EntityHealthController>("EntityHealthController");
export const initEntityHealthController = (entityIdFn: Getter<string>, entityNameFn: Getter<string>) =>
	ctx.set(new EntityHealthController(entityIdFn, entityNameFn));
export const useEntityHealthController = () => ctx.get();
