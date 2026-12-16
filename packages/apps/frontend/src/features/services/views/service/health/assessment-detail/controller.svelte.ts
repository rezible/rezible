import { getEntityHealthAssessmentOptions } from "$lib/api";
import { createQuery } from "@tanstack/svelte-query";
import type { Getter } from "runed";

// A recorded assessment with its rule, buckets and sources. Recorded assessments never change, so it is fetched once.
export class AssessmentDetailController {
	detailQuery;

	constructor(assessmentId: Getter<string>) {
		this.detailQuery = createQuery(() => ({
			...getEntityHealthAssessmentOptions({ path: { id: assessmentId() } }),
			staleTime: Infinity,
		}));
	}
}
