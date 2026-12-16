import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { toast } from "svelte-sonner";
import { Context } from "runed";

import {
	type ApiError,
	errorDisplay,
	listChangeProposalsOptions,
	listIncidentChangesOptions,
	listIncidentChangesQueryKey,
	listRuntimeChangesOptions,
	removeIncidentChangeMutation,
	setIncidentChangeMutation,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import {
	type IncidentChangeRole,
	incidentChangeRows,
	runtimeChangeLabel,
} from "$features/incidents/lib/changes";
import { useIncidentView } from "../../controller.svelte";

const PICKER_PAGE_SIZE = 50;

export type ChangeOption = {
	id: string;
	label: string;
	/** Where a runtime change happened. */
	environment: string | undefined;
	occurredAt: string | undefined;
};

/** The changes explicitly linked to the incident, and the controls that link and manage them. */
class IncidentChangesController {
	private view = useIncidentView();
	private queryClient = useQueryClient();

	private incidentId = $derived(this.view.incidentId);

	changesQuery = createQuery(() => ({
		...listIncidentChangesOptions({ path: { id: this.incidentId } }),
		enabled: !!this.incidentId,
	}));
	private changes = $derived(this.changesQuery.data?.data ?? []);
	rows = $derived(incidentChangeRows(this.changes));

	// Recent runtime changes, newest first, to link one as a candidate cause.
	linkingRuntimeChange = $state(false);
	private runtimeChangesPaginator = createPaginatedQuery({
		source: "local",
		queryOptions: (pagination) => ({
			...listRuntimeChangesOptions({ query: { ...pagination, pageSize: PICKER_PAGE_SIZE } }),
			enabled: this.linkingRuntimeChange,
		}),
	});
	private runtimeChangesQuery = $derived(this.runtimeChangesPaginator.query);
	runtimeChangeOptions = $derived(this.buildRuntimeChangeOptions());
	runtimeChangesLoading = $derived(this.runtimeChangesQuery.isPending);

	// Open proposals, to link one as the planned fix.
	planningFix = $state(false);
	private proposalsPaginator = createPaginatedQuery({
		source: "local",
		queryOptions: (pagination) => ({
			...listChangeProposalsOptions({
				query: { ...pagination, state: "open", pageSize: PICKER_PAGE_SIZE },
			}),
			enabled: this.planningFix,
		}),
	});
	private proposalsQuery = $derived(this.proposalsPaginator.query);
	proposalOptions = $derived(this.buildProposalOptions());
	proposalsLoading = $derived(this.proposalsQuery.isPending);

	private setChangeMutation = createMutation(() => ({
		...setIncidentChangeMutation(),
		onSuccess: () => this.refresh(),
		onError: (error) => this.toastError(error),
	}));
	private removeChangeMutation = createMutation(() => ({
		...removeIncidentChangeMutation(),
		onSuccess: () => this.refresh(),
		onError: (error) => this.toastError(error),
	}));
	changePending = $derived(this.setChangeMutation.isPending || this.removeChangeMutation.isPending);

	linkRuntimeChange = (runtimeChangeId: string) => {
		this.linkingRuntimeChange = false;
		this.setChange({ runtimeChangeId, role: "candidate" });
	};

	planFix = (proposalId: string) => {
		this.planningFix = false;
		this.setChange({ changeProposalId: proposalId, role: "fix" });
	};

	setRole = (changeId: string, role: IncidentChangeRole) => {
		const change = this.changes.find((candidate) => candidate.id === changeId);
		if (!change) {
			return;
		}
		this.setChange({
			runtimeChangeId: change.attributes.runtimeChange?.id,
			changeProposalId: change.attributes.proposal?.id,
			role,
			note: change.attributes.note,
		});
	};

	removeChange = (changeId: string) => {
		if (!this.incidentId || this.changePending) {
			return;
		}
		this.removeChangeMutation.mutate({ path: { id: this.incidentId, changeId } });
	};

	private buildRuntimeChangeOptions(): ChangeOption[] {
		const linked = new Set<string>();
		for (const change of this.changes) {
			const runtimeChangeId = change.attributes.runtimeChange?.id;
			if (runtimeChangeId) {
				linked.add(runtimeChangeId);
			}
		}
		const options: ChangeOption[] = [];
		for (const runtimeChange of this.runtimeChangesQuery.data?.data ?? []) {
			if (linked.has(runtimeChange.id)) {
				continue;
			}
			options.push({
				id: runtimeChange.id,
				label: runtimeChangeLabel(runtimeChange.attributes),
				environment: runtimeChange.attributes.environmentName || undefined,
				occurredAt: runtimeChange.attributes.occurredAt,
			});
		}
		return options;
	}

	private buildProposalOptions(): ChangeOption[] {
		const linked = new Set<string>();
		for (const change of this.changes) {
			const proposalId = change.attributes.proposal?.id;
			if (proposalId) {
				linked.add(proposalId);
			}
		}
		const options: ChangeOption[] = [];
		for (const proposal of this.proposalsQuery.data?.data ?? []) {
			if (linked.has(proposal.id)) {
				continue;
			}
			options.push({
				id: proposal.id,
				label: `#${proposal.attributes.number} ${proposal.attributes.title}`,
				environment: undefined,
				occurredAt: undefined,
			});
		}
		return options;
	}

	private setChange(attributes: {
		role: IncidentChangeRole;
		runtimeChangeId?: string;
		changeProposalId?: string;
		note?: string;
	}) {
		if (!this.incidentId || this.changePending) {
			return;
		}
		this.setChangeMutation.mutate({ path: { id: this.incidentId }, body: { attributes } });
	}

	private async refresh() {
		await this.queryClient.invalidateQueries({
			queryKey: listIncidentChangesQueryKey({ path: { id: this.incidentId } }),
		});
	}

	private toastError(error: ApiError) {
		const display = errorDisplay(error);
		toast.error(display.title, { description: display.detail });
	}
}

const ctx = new Context<IncidentChangesController>("IncidentChangesController");
export const initIncidentChangesController = () => ctx.set(new IncidentChangesController());
export const useIncidentChangesController = () => ctx.get();
