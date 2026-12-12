import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { goto } from "$app/navigation";
import {
	type ApiError,
	listEnvironmentsOptions,
	listKnowledgeGraphEntitiesOptions,
	listSituationsQueryKey,
	reportSituationMutation,
} from "$lib/api";
import { defaultReportEnvironmentId } from "$features/situations/lib/report";
import { situationHref } from "$features/situations/lib/routes";

export const REPORT_TITLE_MAX_LENGTH = 200;
export const REPORT_DESCRIPTION_MAX_LENGTH = 4000;

type ServiceOption = { id: string; name: string };

/** A person's report that something is wrong, which opens a raised situation. */
export class ReportSituationDialog {
	private queryClient = useQueryClient();

	open = $state(false);
	title = $state("");
	description = $state("");
	// The environment the reporter picked, empty when they cleared it; undefined until they pick.
	private pickedEnvironmentId = $state<string>();
	serviceId = $state("");
	// Services are found by name, since a tenant can have more than one page of them.
	serviceSearch = $state("");
	error = $state<ApiError>();

	private environmentsQuery = createQuery(() => ({ ...listEnvironmentsOptions(), enabled: this.open }));
	environments = $derived(this.environmentsQuery.data?.data ?? []);
	environmentId = $derived(this.pickedEnvironmentId ?? defaultReportEnvironmentId(this.environments));

	private servicesQuery = createQuery(() => ({
		...listKnowledgeGraphEntitiesOptions({
			query: {
				category: ["container"],
				kind: ["service"],
				search: this.serviceSearch.trim() || undefined,
				pageSize: 50,
			},
		}),
		enabled: this.open,
	}));
	// The picked service stays selectable when the search no longer finds it.
	private pickedService = $state<ServiceOption>();
	serviceOptions = $derived.by(() => {
		const options: ServiceOption[] = [];
		for (const service of this.servicesQuery.data?.data ?? []) {
			options.push({ id: service.id, name: service.attributes.displayName });
		}
		const picked = this.pickedService;
		if (picked && !options.some((option) => option.id === picked.id)) {
			options.unshift(picked);
		}
		return options;
	});

	private reportMutation = createMutation(() => ({
		...reportSituationMutation(),
		onSuccess: async (response) => {
			this.open = false;
			await this.queryClient.invalidateQueries({ queryKey: listSituationsQueryKey() });
			await goto(situationHref(response.data.attributes.reference));
		},
		onError: (error) => {
			this.error = error;
		},
	}));

	reporting = $derived(this.reportMutation.isPending);
	canReport = $derived(this.title.trim() !== "" && this.environmentId !== "" && !this.reporting);

	openDialog = () => {
		this.title = "";
		this.description = "";
		this.pickedEnvironmentId = undefined;
		this.serviceId = "";
		this.serviceSearch = "";
		this.pickedService = undefined;
		this.error = undefined;
		this.open = true;
	};

	pickEnvironment = (environmentId: string) => {
		this.pickedEnvironmentId = environmentId;
	};

	pickService = (serviceId: string) => {
		this.serviceId = serviceId;
		this.pickedService = this.serviceOptions.find((option) => option.id === serviceId);
	};

	report = () => {
		if (!this.canReport) {
			return;
		}
		this.error = undefined;
		const description = this.description.trim();
		this.reportMutation.mutate({
			body: {
				attributes: {
					title: this.title.trim(),
					description: description || undefined,
					environmentId: this.environmentId,
					serviceId: this.serviceId || undefined,
				},
			},
		});
	};
}
