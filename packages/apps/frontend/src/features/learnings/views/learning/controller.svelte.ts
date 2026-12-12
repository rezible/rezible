import { goto } from "$app/navigation";
import { resolve } from "$app/paths";
import { getWatchOptions, getOperationalLearningOptions } from "$lib/api";
import { createQuery } from "@tanstack/svelte-query";
import type { Getter } from "runed";

import {
	LearningActionsController,
	provideLearningActions,
} from "$features/learnings/components/operational-learnings";
import { contradictionSourceView, learningEvidenceViews } from "$features/learnings/lib/evidence";

export function learningHref(id: string) {
	return resolve("/learnings/[id]", { id });
}

/** One learning, where Home sends a member to resolve its conflict. Replacing it opens the replacement. */
export class LearningViewController extends LearningActionsController {
	learningQuery: ReturnType<typeof createLearningQuery>;

	constructor(id: Getter<string>) {
		super(undefined, (replacement) => goto(learningHref(replacement.id)));
		this.learningQuery = createLearningQuery(id);
	}

	// Getters, since the query is created in the constructor after the fields are initialized.
	get learning() {
		return this.learningQuery.data?.data;
	}

	get evidence() {
		return learningEvidenceViews(this.learning?.attributes.evidence ?? []);
	}

	/** Each open contradiction's reasoning beside what it was found from and how many records it cites. */
	get contradictionSources() {
		return (this.learning?.attributes.openContradictions ?? []).map((contradiction) => ({
			source: contradictionSourceView(contradiction),
			rationale: contradiction.rationale,
			citedCount: contradiction.evidenceIds.length,
		}));
	}

	get replacementHref() {
		const replacementId = this.learning?.attributes.supersededById;
		if (!replacementId) {
			return undefined;
		}
		return learningHref(replacementId);
	}

	// The cited watch shown in place, read by its ID.
	openWatchId = $state<string>();
	openWatchQuery = createQuery(() => ({
		...getWatchOptions({ path: { id: this.openWatchId ?? "" } }),
		enabled: this.openWatchId !== undefined,
	}));

	toggleWatch = (id: string) => {
		this.openWatchId = this.openWatchId === id ? undefined : id;
	};

	get editing() {
		return !!this.learning && this.superseding?.id === this.learning.id;
	}
}

function createLearningQuery(id: Getter<string>) {
	return createQuery(() => getOperationalLearningOptions({ path: { id: id() } }));
}

export const initLearningViewController = (id: Getter<string>) => {
	const controller = new LearningViewController(id);
	provideLearningActions(controller);
	return controller;
};
