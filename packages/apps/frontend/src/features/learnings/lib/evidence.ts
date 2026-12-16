import { resolve } from "$app/paths";
import type { OperationalLearningContradiction, OperationalLearningEvidence } from "$lib/api";

/**
 * Where a learning's support or contradiction came from: the page that shows it, or the watch shown in
 * place, when there is one.
 */
export type LearningSourceView = {
	key: string;
	label: string;
	href: string | undefined;
	watchId?: string;
};

function situationHref(ref: string) {
	return resolve("/situations/[ref]/[[view=situationView]]", { ref });
}

/** The observations supporting a learning. Provider reads, graph evidence and changes have no page. */
export function learningEvidenceViews(evidence: OperationalLearningEvidence[]): LearningSourceView[] {
	return evidence.map((item) => {
		const view: LearningSourceView = { key: item.observationKey, label: "", href: undefined };
		switch (item.kind) {
			case "situation":
				view.label = `Situation ${item.situationReference ?? ""}`.trim();
				view.href = situationHref(item.situationReference ?? item.referenceId);
				break;
			case "incident":
				view.label = `Incident ${item.incidentReference ?? ""}`.trim();
				view.href = resolve("/incidents/[ref]/[[view=incidentView]]", {
					ref: item.incidentReference ?? item.referenceId,
				});
				break;
			case "watch":
				view.label = "Deployment watch";
				view.watchId = item.referenceId;
				break;
			case "provider_read":
				view.label = "Provider read";
				break;
			case "knowledge_evidence":
				view.label = "Knowledge graph evidence";
				break;
			case "change_point":
				view.label = "Change";
				break;
			case "normalized_event":
				view.label = "Event";
				view.href = resolve("/events/[id]", { id: item.referenceId });
				break;
		}
		return view;
	});
}

/** What the extraction that found a contradiction read: a closed situation, or an outcome verification. */
export function contradictionSourceView(contradiction: OperationalLearningContradiction): LearningSourceView {
	if (contradiction.sourceKind === "situation") {
		return {
			key: contradiction.id,
			label: "A closed situation",
			href: situationHref(contradiction.sourceId),
		};
	}
	return { key: contradiction.id, label: "An outcome verification", href: undefined };
}
