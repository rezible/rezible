import type { IncidentAttributes, IncidentMilestone } from "$lib/api";

/** Whether the incident is observed from an external incident tool rather than managed in Rezible. */
export function isExternalResource(attributes: IncidentAttributes): boolean {
	return Boolean(attributes.ref);
}

export type ResponseAction = "mitigated" | "mitigationFailed" | "resolve" | "reopen";

/**
 * The response actions an incident offers. A started incident can be mitigated or resolved; a mitigated one
 * can return to started, when its mitigation failed, or be resolved. A resolved one can be reopened by a new
 * impact, when reopening is allowed; its review stays as it is. Nothing is offered for an incident whose
 * response is not managed in Rezible.
 */
export function responseActions(
	state: IncidentAttributes["responseState"],
	canManage: boolean,
	canReopen: boolean
): ResponseAction[] {
	if (!canManage) {
		return [];
	}
	switch (state) {
		case "started":
			return ["mitigated", "resolve"];
		case "mitigated":
			return ["mitigationFailed", "resolve"];
		case "resolved":
			if (canReopen) {
				return ["reopen"];
			}
			return [];
	}
}

/** When the incident was last resolved, if it was. */
export function latestResolution(milestones: IncidentMilestone[]): string | undefined {
	return orderedMilestones(milestones).findLast((milestone) => milestone.attributes.kind === "resolution")
		?.attributes.timestamp;
}

/** Only an impact after the latest resolution reopens the incident. */
export function reopensAfter(timestamp: string, resolvedAt: string): boolean {
	return Date.parse(timestamp) > Date.parse(resolvedAt);
}

/** Milestones oldest first. Equal times are ordered by ID. */
export function orderedMilestones(milestones: IncidentMilestone[]): IncidentMilestone[] {
	return [...milestones].sort((left, right) => {
		const byTime = Date.parse(left.attributes.timestamp) - Date.parse(right.attributes.timestamp);
		if (byTime !== 0) {
			return byTime;
		}
		if (left.id === right.id) {
			return 0;
		}
		if (left.id < right.id) {
			return -1;
		}
		return 1;
	});
}

/** The impact milestones recorded while the incident was mitigated: each records that a mitigation failed. */
export function failedMitigationIds(milestones: IncidentMilestone[]): Set<string> {
	const failed = new Set<string>();
	let mitigated = false;
	for (const milestone of orderedMilestones(milestones)) {
		const kind = milestone.attributes.kind;
		if (kind === "impact") {
			if (mitigated) {
				failed.add(milestone.id);
			}
			mitigated = false;
		} else if (kind === "mitigation") {
			mitigated = true;
		}
	}
	return failed;
}
