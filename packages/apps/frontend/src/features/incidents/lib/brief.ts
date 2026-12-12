import type { WatchAttributes, IncidentBrief, IncidentChange, IncidentChangeAttributes } from "$lib/api";
import type { StatusPresentation } from "$components/common/status-badge/status";
import { watchStatusLabel } from "$features/services/lib/watch-detail";
import { recoveryStatus } from "$features/situations/lib/outcomes";

export type IncidentChangeRole = IncidentChangeAttributes["role"];

export const INCIDENT_CHANGE_ROLE_OPTIONS: { value: IncidentChangeRole; label: string }[] = [
	{ value: "candidate", label: "Candidate" },
	{ value: "contributing", label: "Contributing" },
	{ value: "fix", label: "Fix" },
];

/** How many unlinked deployments the brief offers to link. */
const MAX_DEPLOYMENT_CANDIDATES = 5;
/** How many shipped pull requests the brief highlights, and how many of each one's files. */
const MAX_PULL_REQUESTS = 5;
const MAX_PULL_REQUEST_FILES = 3;

export type IncidentChangeRow = {
	id: string;
	label: string;
	role: IncidentChangeRole;
	/** Tells a planned fix, linked to a proposal that has not taken effect, from an applied one. */
	roleLabel: string;
	note: string;
	href: string | undefined;
};

/** A deployment of a linked situation's service, in its running copy after it opened, not yet linked. */
export type DeploymentCandidate = {
	changePointId: string;
	label: string;
	/** When it started relative to the situation, and where it landed when that may not be its running copy. */
	timing: string;
	situationTitle: string;
};

export type RecoveryRow = {
	id: string;
	situationTitle: string;
	status: StatusPresentation;
	source: "Measured" | "Stated";
	summary: string;
	/** The watch that measured it, which the brief can open. */
	watchId: string | undefined;
};

export type WatchRow = {
	id: string;
	situationTitle: string;
	status: string;
};

export type PullRequestRow = {
	id: string;
	label: string;
	href: string | undefined;
	files: string[];
	/** How many changed files are not listed. */
	moreFiles: number;
};

export type LearningRow = { id: string; body: string };

/** Names a linked change for people: a proposal by number and title, a runtime change by subjects and version. */
export function incidentChangeLabel(change: IncidentChange): string {
	const { proposal, runtimeChange } = change.attributes;
	if (proposal) {
		return `#${proposal.attributes.number} ${proposal.attributes.title}`;
	}
	if (!runtimeChange) {
		return "Linked change";
	}
	const attributes = runtimeChange.attributes;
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

export function changeRows(brief: IncidentBrief): IncidentChangeRow[] {
	return brief.changes.map((change) => ({
		id: change.id,
		label: incidentChangeLabel(change),
		role: change.attributes.role,
		roleLabel: roleLabel(change.attributes),
		note: change.attributes.note,
		href:
			change.attributes.proposal?.attributes.externalUrl ??
			change.attributes.runtimeChange?.attributes.externalUrl,
	}));
}

/**
 * Deployments of the situations' services that reached their running copy, or may have, before or after they
 * opened, which no link names yet. The situation brief orders them same copy first, then after opening first.
 */
export function deploymentCandidates(brief: IncidentBrief): DeploymentCandidate[] {
	const linked = new Set<string>();
	for (const change of brief.changes) {
		if (change.attributes.runtimeChange) {
			linked.add(change.attributes.runtimeChange.id);
		}
	}
	const candidates: DeploymentCandidate[] = [];
	for (const situation of brief.situations) {
		const summary = situation.summary;
		const serviceNames = new Map<string, string>();
		for (const service of summary.brief.services) {
			serviceNames.set(service.entityId, service.displayName);
		}
		for (const service of summary.brief.changes.services) {
			for (const deployment of service.deployments) {
				const relation = deployment.environmentScopeRelation;
				if (relation !== "same" && relation !== "may_overlap") {
					continue;
				}
				if (linked.has(deployment.id) || candidates.length === MAX_DEPLOYMENT_CANDIDATES) {
					continue;
				}
				linked.add(deployment.id);
				let label = `Deployment of ${serviceNames.get(service.serviceId) ?? "the service"}`;
				const version = deployment.version || deployment.sha.slice(0, 7);
				if (version) {
					label += ` ${version}`;
				}
				let timing = deployment.afterOpened ? "after it opened" : "before it opened";
				if (relation === "may_overlap") {
					timing += ", in a segment that may overlap";
				}
				candidates.push({
					changePointId: deployment.id,
					label,
					timing,
					situationTitle: summary.situation.title,
				});
			}
		}
	}
	return candidates;
}

/** Each situation's measured or stated recovery. */
export function recoveryRows(brief: IncidentBrief): RecoveryRow[] {
	return brief.situations.flatMap((situation) =>
		situation.outcomes.map((outcome) => ({
			id: outcome.id,
			situationTitle: situation.summary.situation.title,
			status: recoveryStatus(outcome.attributes.recoveryVerdict),
			source: outcome.attributes.watchId ? "Measured" : "Stated",
			summary: outcome.attributes.summary,
			watchId: outcome.attributes.watchId,
		}))
	);
}

/** The situations' watches that have no verified outcome yet, as they stand. */
export function watchRows(brief: IncidentBrief): WatchRow[] {
	return brief.situations.flatMap((situation) =>
		situation.watches
			.filter((watch) => !watch.outcome)
			.map((watch) => ({
				id: watch.id,
				situationTitle: situation.summary.situation.title,
				status: watchStatusLabel(watch.status as WatchAttributes["status"]).label,
			}))
	);
}

/** The merged pull requests the situations' deployments shipped, each once, with the first files they changed. */
export function pullRequestRows(brief: IncidentBrief): PullRequestRow[] {
	const seen = new Set<string>();
	const rows: PullRequestRow[] = [];
	for (const situation of brief.situations) {
		for (const proposal of situation.summary.proposals) {
			if (seen.has(proposal.id) || rows.length === MAX_PULL_REQUESTS) {
				continue;
			}
			seen.add(proposal.id);
			const files = proposal.changedFiles.slice(0, MAX_PULL_REQUEST_FILES);
			rows.push({
				id: proposal.id,
				label: `#${proposal.number} ${proposal.title}`,
				href: proposal.url,
				files,
				moreFiles: Math.max(0, proposal.totalFiles - files.length),
			});
		}
	}
	return rows;
}

/** The learnings the situations are evidence for, then precedents on their services, as the brief lists them. */
export function learningRows(brief: IncidentBrief): LearningRow[] {
	return brief.learnings.map((learning) => ({ id: learning.id, body: learning.body }));
}
