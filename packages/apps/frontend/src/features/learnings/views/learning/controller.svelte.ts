import { goto } from "$app/navigation";
import { resolve } from "$app/paths";
import { getWatchOptions, getOperationalLearningOptions } from "$lib/api";
import { createQuery } from "@tanstack/svelte-query";
import type { Getter } from "runed";

import {
	LearningActionsController,
	provideLearningActions,
} from "$features/learnings/components/operational-learnings";
import { entityHref } from "$features/system/lib/routes";
import { contradictionSourceView, learningEvidenceViews } from "$features/learnings/lib/evidence";
import {
	learningHealth,
	learningKindLabel,
	learningOriginLabel,
	learningScopeLabel,
} from "$features/learnings/lib/learning";

export type LearningSubjectView = {
	key: string;
	label: string;
	href: string | undefined;
};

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

	get attributes() {
		return this.learning?.attributes;
	}

	get kindLabel() {
		if (!this.attributes) {
			return "Learning";
		}
		return learningKindLabel(this.attributes.kind);
	}

	get health() {
		if (!this.attributes) {
			return undefined;
		}
		return learningHealth(this.attributes);
	}

	get originLabel() {
		if (!this.attributes) {
			return "";
		}
		return learningOriginLabel(this.attributes.origin);
	}

	get scopeLabel() {
		if (!this.attributes) {
			return "";
		}
		return learningScopeLabel(this.attributes);
	}

	get active() {
		return this.attributes?.status === "active";
	}

	/** What the learning is about. An entity opens its detail page; a relationship has no page. */
	get subjects(): LearningSubjectView[] {
		return (this.attributes?.subjects ?? []).map((subject, index) => {
			let href: string | undefined;
			if (subject.knowledgeEntityId) {
				href = entityHref(subject.knowledgeEntityId);
			}
			const key = subject.knowledgeEntityId ?? subject.knowledgeRelationshipId ?? `${index}`;
			return { key, label: subject.label, href };
		});
	}

	get evidence() {
		return learningEvidenceViews(this.learning?.attributes.evidence ?? []);
	}

	/** Each open contradiction's reasoning beside what it was found from and how many records it cites. */
	get contradictionSources() {
		return (this.learning?.attributes.openContradictions ?? []).map((contradiction) => ({
			source: contradictionSourceView(contradiction),
			rationale: contradiction.rationale,
			proposedBody: contradiction.proposedBody,
			createdAt: contradiction.createdAt,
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
