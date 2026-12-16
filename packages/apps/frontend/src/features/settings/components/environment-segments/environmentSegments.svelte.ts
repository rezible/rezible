import {
	addEnvironmentSegmentAliasMutation,
	archiveEnvironmentSegmentMutation,
	createEnvironmentSegmentMutation,
	listEnvironmentsQueryKey,
	removeEnvironmentAliasMutation,
	renameEnvironmentSegmentMutation,
	type ApiError,
	type EnvironmentAlias,
	type EnvironmentSegment,
} from "$lib/api";
import { createMutation, useQueryClient } from "@tanstack/svelte-query";
import { toast } from "svelte-sonner";

import { normalizeReportedValue, segmentRows } from "$features/settings/lib/environments";

// The segment a new one is being created under: null for a top-level segment, undefined when none is.
type NewSegmentParent = string | null | undefined;

export class EnvironmentSegmentsController {
	private queryClient = useQueryClient();
	private environmentId: () => string;
	private segments: () => EnvironmentSegment[];

	error = $state<ApiError>();

	newSegmentParent = $state<NewSegmentParent>();
	newSegmentName = $state("");
	newSegmentAlias = $state("");
	// The suggested alias follows the display name until it is edited.
	private newAliasEdited = $state(false);
	newSegmentAliasValue = $derived(normalizeReportedValue(this.newSegmentAlias));
	addingSegment = $derived(this.newSegmentParent !== undefined);

	renamingId = $state<string>();
	renameValue = $state("");

	// The segment whose alias is being typed.
	aliasSegmentId = $state<string>();
	aliasInput = $state("");
	aliasInputValue = $derived(normalizeReportedValue(this.aliasInput));

	archiveOpen = $state(false);
	// The segment the archive dialog names, kept until the dialog has animated closed.
	archiveCandidate = $state<EnvironmentSegment>();
	archiveCandidateName = $derived(this.archiveCandidate?.attributes.displayName ?? "");
	archiveError = $state<ApiError>();

	constructor(environmentId: () => string, segments: () => EnvironmentSegment[]) {
		this.environmentId = environmentId;
		this.segments = segments;
	}

	// A getter, not a derived field: the field initializers run before the constructor assigns the source.
	get rows() {
		return segmentRows(this.segments());
	}

	private onSaved = async () => {
		this.error = undefined;
		toast.success("Settings saved.");
		await this.queryClient.invalidateQueries({ queryKey: listEnvironmentsQueryKey() });
	};

	private onError = (err: ApiError) => {
		this.error = err;
	};

	private createMut = createMutation(() => ({
		...createEnvironmentSegmentMutation(),
		onSuccess: async () => {
			this.closeNewSegment();
			await this.onSaved();
		},
		onError: this.onError,
	}));

	private renameMut = createMutation(() => ({
		...renameEnvironmentSegmentMutation(),
		onSuccess: async () => {
			this.closeRename();
			await this.onSaved();
		},
		onError: this.onError,
	}));

	private archiveMut = createMutation(() => ({
		...archiveEnvironmentSegmentMutation(),
		onSuccess: async () => {
			this.archiveOpen = false;
			await this.onSaved();
		},
		onError: (err: ApiError) => {
			this.archiveError = err;
		},
	}));

	private addAliasMut = createMutation(() => ({
		...addEnvironmentSegmentAliasMutation(),
		onSuccess: async () => {
			this.closeAlias();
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
			this.renameMut.isPending ||
			this.archiveMut.isPending ||
			this.addAliasMut.isPending ||
			this.removeAliasMut.isPending
	);
	archiving = $derived(this.archiveMut.isPending);

	parentName(parentId: NewSegmentParent) {
		const parent = this.segments().find((segment) => segment.id === parentId);
		return parent?.attributes.displayName;
	}

	openNewSegment = (parentId: string | null) => {
		this.closeRename();
		this.closeAlias();
		this.newSegmentParent = parentId;
		this.newSegmentName = "";
		this.newSegmentAlias = "";
		this.newAliasEdited = false;
	};

	closeNewSegment = () => {
		this.newSegmentParent = undefined;
	};

	setNewSegmentName = (name: string) => {
		this.newSegmentName = name;
		if (!this.newAliasEdited) {
			this.newSegmentAlias = normalizeReportedValue(name);
		}
	};

	setNewSegmentAlias = (alias: string) => {
		this.newAliasEdited = true;
		this.newSegmentAlias = alias;
	};

	createSegment = () => {
		const displayName = this.newSegmentName.trim();
		if (this.saving || !this.addingSegment || !displayName) {
			return;
		}

		const aliases: string[] = [];
		if (this.newSegmentAliasValue) {
			aliases.push(this.newSegmentAliasValue);
		}
		let parentId: string | undefined;
		if (this.newSegmentParent) {
			parentId = this.newSegmentParent;
		}
		this.createMut.mutate({
			path: { id: this.environmentId() },
			body: { attributes: { displayName, aliases, parentId } },
		});
	};

	openRename = (segment: EnvironmentSegment) => {
		this.closeNewSegment();
		this.closeAlias();
		this.renamingId = segment.id;
		this.renameValue = segment.attributes.displayName;
	};

	closeRename = () => {
		this.renamingId = undefined;
	};

	saveRename = () => {
		const displayName = this.renameValue.trim();
		if (this.saving || !this.renamingId || !displayName) {
			return;
		}
		this.renameMut.mutate({
			path: { id: this.renamingId },
			body: { attributes: { displayName } },
		});
	};

	openAlias = (segment: EnvironmentSegment) => {
		this.closeNewSegment();
		this.closeRename();
		this.aliasSegmentId = segment.id;
		this.aliasInput = "";
	};

	closeAlias = () => {
		this.aliasSegmentId = undefined;
	};

	saveAlias = () => {
		if (this.saving || !this.aliasSegmentId || !this.aliasInputValue) {
			return;
		}
		this.addAliasMut.mutate({
			path: { id: this.aliasSegmentId },
			body: { attributes: { value: this.aliasInputValue } },
		});
	};

	removeAlias = (alias: EnvironmentAlias) => {
		if (this.saving) {
			return;
		}
		this.removeAliasMut.mutate({ path: { id: alias.id } });
	};

	requestArchive = (segment: EnvironmentSegment) => {
		this.archiveError = undefined;
		this.archiveCandidate = segment;
		this.archiveOpen = true;
	};

	cancelArchive = () => {
		if (this.archiving) {
			return;
		}
		this.archiveOpen = false;
	};

	// A dialog reopened for another segment before the close finished keeps its new segment.
	archiveDialogSettled = (open: boolean) => {
		if (!open && !this.archiveOpen) {
			this.archiveCandidate = undefined;
		}
	};

	confirmArchive = () => {
		if (this.saving || !this.archiveOpen || !this.archiveCandidate) {
			return;
		}
		this.archiveMut.mutate({ path: { id: this.archiveCandidate.id } });
	};
}
