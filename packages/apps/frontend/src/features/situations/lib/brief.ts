import type {
	InvestigationNextCheck,
	InvestigationReportAttributes,
	SituationBrief,
	SituationBriefDeployment,
	SituationBriefMergedChange,
	SituationBriefService,
	SituationSegment,
	SituationUnconfirmedMatch,
} from "$lib/api";
import {
	providerReadRangeLabel,
	providerReadView,
	referenceNumbers,
	type ProviderReadView,
} from "./investigation-outputs";

/** The Brief tab's sections after the header, in the order they are shown. */
export type BriefSection =
	| { kind: "interpretation"; nextChecks: NextCheckView[] }
	| { kind: "observations" }
	| { kind: "services"; services: BriefServiceView[] }
	| { kind: "changes"; state: ChangesState }
	| { kind: "checked"; state: CheckedState }
	| { kind: "unseen"; state: UnseenState };

/** The brief's load state: its sections that come from it show it while it is not loaded. */
export type BriefLoad = { kind: "loading" } | { kind: "error" } | { kind: "loaded"; brief: SituationBrief };

export type NextCheckView = { key: string; check: string; reason: string };

export type UnconfirmedMatchView = {
	key: string;
	proposalId: string;
	/** "May also be `checkout` (unconfirmed)". */
	label: string;
	value: string;
	rationale: string;
};

export type BriefServiceView = {
	id: string;
	name: string;
	unconfirmedMatches: UnconfirmedMatchView[];
};

/** Where a deployment links: its own page, or the evidence that reported it. */
export type DeploymentLink = { kind: "url"; href: string } | { kind: "evidence"; evidenceId: string };

export type MergedChangeView = {
	id: string;
	title: string;
	/** "#42 by alice". */
	detail: string;
	mergedAt: string;
	href: string | undefined;
	linkLabel: string;
};

export type DeploymentView = {
	id: string;
	title: string;
	deployedAt: string;
	/** "Production · US / Cell 3", "Production", or "Production · segment not stated" where one was observed. */
	environmentScope: string;
	/** "May overlap" or "Other segment"; undefined for the same environment scope, or another environment. */
	relationLabel: string | undefined;
	status: string;
	afterOpened: boolean;
	link: DeploymentLink | undefined;
	mergedChanges: MergedChangeView[];
	mergedChangesCut: boolean;
	/** Why merged changes cannot be linked; undefined when they can. */
	unlinkedReason: string | undefined;
};

export type ServiceChangesView = BriefServiceView & {
	/** Why the service's changes could not be looked up; undefined when they were. */
	unavailableReason: string | undefined;
	/** In the situation's environment, the same segment first, then may overlap, then other segment. */
	deployments: DeploymentView[];
	otherEnvironments: DeploymentView[];
	limits: string[];
};

export type ChangesWindow = { start: string; end: string; label: string };

export type ChangesState =
	| { kind: "loading" }
	| { kind: "error" }
	| { kind: "no_services" }
	| { kind: "not_reported"; reason: string; services: BriefServiceView[] }
	| { kind: "nothing_found"; window: ChangesWindow; services: BriefServiceView[] }
	| { kind: "deployments"; window: ChangesWindow; services: ServiceChangesView[] };

export type CheckedReadView = { id: string; number: number; read: ProviderReadView };

export type CheckedState =
	{ kind: "no_report" } | { kind: "none_cited" } | { kind: "reads"; reads: CheckedReadView[] };

export type UnseenState =
	| { kind: "loading" }
	| { kind: "error" }
	| { kind: "entries"; entries: { key: string; kind: string; text: string }[] };

const MAX_NEXT_CHECKS = 3;

const MERGED_CHANGE_LINK_LABELS: Record<SituationBriefMergedChange["link"], string> = {
	compare_range: "PR in deployed commit range",
	exact_sha: "Deployed commit",
	window_fallback: "Merged since the previous deployment",
};

/** Only the same environment scope is a match; a deployment that may overlap is never worded as one. */
const ENVIRONMENT_SCOPE_RELATION_LABELS: Record<
	SituationBriefDeployment["environmentScopeRelation"],
	string | undefined
> = {
	same: undefined,
	may_overlap: "May overlap",
	other_segment: "Other segment",
	different: undefined,
};

const UNLINKED_REASONS: Record<SituationBriefDeployment["mergedChangesUnlinked"], string | undefined> = {
	"": undefined,
	no_repository: "The deployment names no repository, so merged changes cannot be linked.",
	repository_not_from_code_forge:
		"No code forge has reported this repository, so merged changes cannot be linked.",
};

/** The Brief tab's sections in order, from the brief and the latest report. */
export function briefSections(
	load: BriefLoad,
	report: InvestigationReportAttributes | undefined
): BriefSection[] {
	return [
		{ kind: "interpretation", nextChecks: nextCheckViews(report?.nextChecks ?? []) },
		{ kind: "observations" },
		{ kind: "services", services: briefServices(load) },
		{ kind: "changes", state: changesState(load) },
		{ kind: "checked", state: checkedState(report) },
		{ kind: "unseen", state: unseenState(load) },
	];
}

export function nextCheckViews(nextChecks: InvestigationNextCheck[]): NextCheckView[] {
	return nextChecks.slice(0, MAX_NEXT_CHECKS).map((nextCheck, index) => ({
		key: `${index}:${nextCheck.check}`,
		check: nextCheck.check,
		reason: nextCheck.reason,
	}));
}

export function unconfirmedMatchViews(matches: SituationUnconfirmedMatch[]): UnconfirmedMatchView[] {
	return matches.map((match) => ({
		key: match.proposalId,
		proposalId: match.proposalId,
		label: `May also be ${match.value} (unconfirmed)`,
		value: match.value,
		rationale: match.rationale,
	}));
}

function serviceView(service: SituationBriefService): BriefServiceView {
	return {
		id: service.entityId,
		name: service.displayName,
		unconfirmedMatches: unconfirmedMatchViews(service.unconfirmedMatches),
	};
}

/** The situation's services; empty while the brief is not loaded. */
export function briefServices(load: BriefLoad): BriefServiceView[] {
	if (load.kind !== "loaded") {
		return [];
	}
	return load.brief.services.map(serviceView);
}

export function changesState(load: BriefLoad): ChangesState {
	if (load.kind !== "loaded") {
		return { kind: load.kind };
	}

	const brief = load.brief;
	const services = brief.services.map(serviceView);
	if (services.length === 0) {
		return { kind: "no_services" };
	}

	const changes = brief.changes;
	if (!changes.available) {
		return { kind: "not_reported", reason: changes.unavailableReason, services };
	}

	const window: ChangesWindow = {
		start: changes.start,
		end: changes.end,
		label: providerReadRangeLabel(changes.start, changes.end),
	};
	const changesByService = new Map(
		changes.services.map((serviceChanges) => [serviceChanges.serviceId, serviceChanges])
	);
	const withChanges: ServiceChangesView[] = services.map((service) => {
		const serviceChanges = changesByService.get(service.id);
		return {
			...service,
			unavailableReason: serviceChanges?.unavailableReason || undefined,
			deployments: (serviceChanges?.deployments ?? []).map(deploymentView),
			otherEnvironments: (serviceChanges?.otherEnvironments ?? []).map(deploymentView),
			limits: serviceChanges?.limits ?? [],
		};
	});

	// A service whose changes could not be looked up is shown as such, not as one with nothing found.
	const found = withChanges.some(
		(service) =>
			service.deployments.length > 0 ||
			service.otherEnvironments.length > 0 ||
			service.unavailableReason
	);
	if (!found) {
		return { kind: "nothing_found", window, services };
	}
	return { kind: "deployments", window, services: withChanges };
}

export function deploymentView(deployment: SituationBriefDeployment): DeploymentView {
	let link: DeploymentLink | undefined;
	if (deployment.url) {
		link = { kind: "url", href: deployment.url };
	} else if (deployment.latestEvidenceId) {
		link = { kind: "evidence", evidenceId: deployment.latestEvidenceId };
	}

	return {
		id: deployment.id,
		title: deploymentTitle(deployment),
		deployedAt: deployment.deployedAt,
		environmentScope: environmentScopeLabel(deployment),
		relationLabel: ENVIRONMENT_SCOPE_RELATION_LABELS[deployment.environmentScopeRelation],
		status: deployment.status,
		afterOpened: deployment.afterOpened,
		link,
		mergedChanges: deployment.mergedChanges.map(mergedChangeView),
		mergedChangesCut: deployment.mergedChangesCut,
		unlinkedReason: UNLINKED_REASONS[deployment.mergedChangesUnlinked],
	};
}

function environmentScopeLabel(deployment: SituationBriefDeployment) {
	const environmentName = deployment.environment.displayName;
	if (deployment.segment) {
		return `${environmentName} · ${segmentPathLabel(deployment.segment)}`;
	}
	if (deployment.environmentScopeRelation === "may_overlap") {
		return `${environmentName} · segment not stated`;
	}
	return environmentName;
}

/** A segment by its path, as "US / Cell 3". */
function segmentPathLabel(segment: SituationSegment) {
	return segment.path.join(" / ");
}

function deploymentTitle(deployment: SituationBriefDeployment) {
	if (deployment.version) {
		return deployment.version;
	}
	if (deployment.sha) {
		return deployment.sha.slice(0, 12);
	}
	return "Deployment";
}

function mergedChangeView(change: SituationBriefMergedChange): MergedChangeView {
	let detail = `#${change.number}`;
	if (change.author) {
		detail = `${detail} by ${change.author}`;
	}

	let href: string | undefined;
	if (change.url) {
		href = change.url;
	}

	return {
		id: change.id,
		title: change.title,
		detail,
		mergedAt: change.mergedAt,
		href,
		linkLabel: MERGED_CHANGE_LINK_LABELS[change.link],
	};
}

/** The latest report's provider read citations, in the order it cites them. */
export function checkedState(report: InvestigationReportAttributes | undefined): CheckedState {
	if (!report) {
		return { kind: "no_report" };
	}
	const numbers = referenceNumbers(report.references);
	const reads: CheckedReadView[] = [];
	for (const reference of report.references) {
		const number = numbers.get(reference.id);
		const seen = reads.some((read) => read.id === reference.id);
		if (reference.kind !== "provider_read" || !reference.providerRead || number === undefined || seen) {
			continue;
		}
		reads.push({ id: reference.id, number, read: providerReadView(reference.providerRead) });
	}
	if (reads.length === 0) {
		return { kind: "none_cited" };
	}
	return { kind: "reads", reads };
}

/**
 * "Environment Production", the situation's environment, followed by the segments its observations stated:
 * "Environment Production · EU, US / Cell 3". Undefined while the brief is not loaded.
 */
export function environmentLabel(load: BriefLoad): string | undefined {
	if (load.kind !== "loaded") {
		return undefined;
	}

	const environmentName = load.brief.environment.displayName;
	const segments = load.brief.segments;
	if (segments.length === 0) {
		return `Environment ${environmentName}`;
	}
	return `Environment ${environmentName} · ${segments.map(segmentPathLabel).join(", ")}`;
}

export function unseenState(load: BriefLoad): UnseenState {
	if (load.kind !== "loaded") {
		return { kind: load.kind };
	}
	const entries = load.brief.unseen.map((unseen, index) => ({
		key: `${index}:${unseen.kind}`,
		kind: unseen.kind,
		text: unseen.text,
	}));
	return { kind: "entries", entries };
}
