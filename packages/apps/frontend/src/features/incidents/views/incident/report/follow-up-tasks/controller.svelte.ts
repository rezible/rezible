import { createMutation, useQueryClient } from "@tanstack/svelte-query";
import { Context } from "runed";

import {
	archiveTaskMutation,
	createTaskMutation,
	listTasksOptions,
	listTasksQueryKey,
	updateTaskMutation,
	type ApiError,
	type Task,
	type TaskAttributes,
} from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";

import { useIncidentView } from "../../controller.svelte";

type TaskKind = TaskAttributes["kind"];

export const followUpTaskKinds: { kind: TaskKind; label: string }[] = [
	{ kind: "prevent", label: "Prevent" },
	{ kind: "detect", label: "Detect" },
	{ kind: "mitigate", label: "Mitigate" },
	{ kind: "cleanup", label: "Clean up" },
];

export type FollowUpTaskRow = {
	id: string;
	title: string;
	kindLabel: string;
	done: boolean;
	ticketUrl?: string;
};

/** The incident's follow-up tasks, each optionally tracked by an external ticket. */
export class FollowUpTasksController {
	private view = useIncidentView();
	private queryClient = useQueryClient();

	private incidentId = $derived(this.view.incidentId);

	private paginatedTasksQuery = createPaginatedQuery({
		source: "local",
		queryOptions: (pagination) => ({
			...listTasksOptions({ query: { incidentId: this.incidentId, ...pagination } }),
			enabled: !!this.incidentId,
		}),
	});
	tasksQuery = $derived(this.paginatedTasksQuery.query);
	rows = $derived((this.tasksQuery.data?.data ?? []).map((task) => this.row(task)));

	title = $state("");
	kind = $state<TaskKind>("prevent");
	ticketUrl = $state("");
	error = $state<ApiError>();

	private createMut = createMutation(() => ({
		...createTaskMutation(),
		onSuccess: async () => {
			this.title = "";
			this.ticketUrl = "";
			await this.refresh();
		},
		onError: (error) => {
			this.error = error as ApiError;
		},
	}));
	private updateMut = createMutation(() => ({
		...updateTaskMutation(),
		onSuccess: () => this.refresh(),
		onError: (error) => {
			this.error = error as ApiError;
		},
	}));
	private archiveMut = createMutation(() => ({
		...archiveTaskMutation(),
		onSuccess: () => this.refresh(),
		onError: (error) => {
			this.error = error as ApiError;
		},
	}));
	pending = $derived(this.createMut.isPending || this.updateMut.isPending || this.archiveMut.isPending);
	canAdd = $derived(this.title.trim() !== "" && !this.pending);

	setKind = (kind: string) => {
		const option = followUpTaskKinds.find((candidate) => candidate.kind === kind);
		if (option) {
			this.kind = option.kind;
		}
	};

	add = () => {
		if (!this.canAdd || !this.incidentId) {
			return;
		}
		this.error = undefined;
		let ticketUrl: string | undefined;
		if (this.ticketUrl.trim() !== "") {
			ticketUrl = this.ticketUrl.trim();
		}
		this.createMut.mutate({
			body: {
				attributes: {
					title: this.title.trim(),
					kind: this.kind,
					incidentId: this.incidentId,
					ticketUrl,
				},
			},
		});
	};

	toggleDone = (row: FollowUpTaskRow) => {
		this.error = undefined;
		let state: TaskAttributes["state"] = "completed";
		if (row.done) {
			state = "open";
		}
		this.updateMut.mutate({ path: { id: row.id }, body: { attributes: { state } } });
	};

	remove = (row: FollowUpTaskRow) => {
		this.error = undefined;
		this.archiveMut.mutate({ path: { id: row.id } });
	};

	private row(task: Task): FollowUpTaskRow {
		const attributes = task.attributes;
		const kindLabel = followUpTaskKinds.find((option) => option.kind === attributes.kind)?.label ?? "";
		const ticket = attributes.externalTickets.find((candidate) => !!candidate.url);
		return {
			id: task.id,
			title: attributes.title,
			kindLabel,
			done: attributes.state === "completed",
			ticketUrl: ticket?.url,
		};
	}

	private async refresh() {
		await this.queryClient.invalidateQueries({ queryKey: listTasksQueryKey() });
	}
}

const ctx = new Context<FollowUpTasksController>("FollowUpTasksController");
export const initFollowUpTasksController = () => ctx.set(new FollowUpTasksController());
