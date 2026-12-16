import type { SituationActionAttributes } from "$lib/api";

export type IncidentActionKind = SituationActionAttributes["kind"];

export const INCIDENT_ACTION_KIND_OPTIONS: { value: IncidentActionKind; label: string }[] = [
	{ value: "manual", label: "Manual intervention" },
	{ value: "rollback", label: "Rollback" },
	{ value: "deploy", label: "Deploy" },
	{ value: "config", label: "Configuration change" },
	{ value: "other", label: "Other" },
];

export function incidentActionKindLabel(kind: IncidentActionKind) {
	const option = INCIDENT_ACTION_KIND_OPTIONS.find((candidate) => candidate.value === kind);
	if (!option) {
		return "Action";
	}
	return option.label;
}

/** Who recorded the action: a responder by name, or an observed deployment. */
export function incidentActionSource(attributes: SituationActionAttributes) {
	if (attributes.origin === "observed") {
		return "Observed deployment";
	}
	const name = attributes.author?.attributes?.name;
	if (name) {
		return `by ${name}`;
	}
	return "by a responder";
}

/** What is recorded about the action's effect, when anything is. */
export function incidentActionResult(intent: SituationActionAttributes["remedialIntent"]) {
	switch (intent) {
		case "revert":
			return "Reverts a deployment";
		case "human_stated":
			return "Stated as a fix";
		default:
			return undefined;
	}
}
