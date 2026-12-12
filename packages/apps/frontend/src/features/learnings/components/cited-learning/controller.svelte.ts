import { getOperationalLearningOptions } from "$lib/api";
import { createQuery } from "@tanstack/svelte-query";

import { learningHealth, learningKindLabel } from "$features/learnings/lib/learning";

/** A learning a finding cites, read as it is now. */
export class CitedLearningController {
	private learningId: () => string;

	constructor(learningId: () => string) {
		this.learningId = learningId;
	}

	learningQuery = createQuery(() => getOperationalLearningOptions({ path: { id: this.learningId() } }));

	view = $derived.by(() => {
		const learning = this.learningQuery.data?.data;
		if (!learning) {
			return undefined;
		}
		const attributes = learning.attributes;
		return {
			id: learning.id,
			kind: learningKindLabel(attributes.kind),
			health: learningHealth(attributes),
			body: attributes.body,
			flaggable: attributes.status === "active",
		};
	});
}
