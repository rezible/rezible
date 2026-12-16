import type { IncidentChange, IncidentChangeAttributes, RuntimeChangeAttributes } from "$lib/api";
import { safeExternalUrl } from "$lib/utils";

export type IncidentChangeRole = IncidentChangeAttributes["role"];

export const INCIDENT_CHANGE_ROLE_OPTIONS: { value: IncidentChangeRole; label: string }[] = [
	{ value: "candidate", label: "Candidate" },
	{ value: "contributing", label: "Contributing" },
	{ value: "fix", label: "Fix" },
];

export type IncidentChangeRow = {
	id: string;
	label: string;
	role: IncidentChangeRole;
	/** Tells a planned fix, linked to a proposal that has not taken effect, from an applied one. */
	roleLabel: string;
	note: string;
	href: string | undefined;
};

/** Names a linked change for people: a proposal by number and title, a runtime change by subjects and version. */
export function incidentChangeLabel(change: IncidentChange): string {
	const { proposal, runtimeChange } = change.attributes;
	if (proposal) {
		return `#${proposal.attributes.number} ${proposal.attributes.title}`;
	}
	if (!runtimeChange) {
		return "Linked change";
	}
	return runtimeChangeLabel(runtimeChange.attributes);
}

/** Names a runtime change by its kind, subjects and version. */
export function runtimeChangeLabel(attributes: RuntimeChangeAttributes): string {
	const names = attributes.subjects.map((subject) => subject.displayName).filter(Boolean);
	let label = attributes.kind;
	if (names.length) {
		label += ` of ${names.join(", ")}`;
	}
	const deployment = attributes.deployment;
	if (deployment?.versionLabel) {
		label += ` ${deployment.versionLabel}`;
	} else if (deployment?.revisionSha) {
		label += ` ${deployment.revisionSha.slice(0, 7)}`;
	}
	return label;
}

function roleLabel(attributes: IncidentChangeAttributes) {
	if (attributes.planned) {
		return "Planned fix";
	}
	if (attributes.role === "fix") {
		return "Applied fix";
	}
	const option = INCIDENT_CHANGE_ROLE_OPTIONS.find((candidate) => candidate.value === attributes.role);
	return option?.label ?? "Linked";
}

function changeHref(attributes: IncidentChangeAttributes) {
	const proposalUrl = attributes.proposal?.attributes.externalUrl;
	if (proposalUrl) {
		return safeExternalUrl(proposalUrl);
	}
	return safeExternalUrl(attributes.runtimeChange?.attributes.externalUrl);
}

export function incidentChangeRows(changes: IncidentChange[]): IncidentChangeRow[] {
	return changes.map((change) => ({
		id: change.id,
		label: incidentChangeLabel(change),
		role: change.attributes.role,
		roleLabel: roleLabel(change.attributes),
		note: change.attributes.note,
		href: changeHref(change.attributes),
	}));
}
