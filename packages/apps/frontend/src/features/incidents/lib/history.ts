import type {
	IncidentMilestone,
	IncidentMilestoneAttributes,
	SituationAction,
	SystemAnalysisEntry,
} from "$lib/api";
import { incidentActionKindLabel, incidentActionResult, incidentActionSource } from "./actions";
import { failedMitigationIds } from "./response";
import { milestoneLabels } from "./status";

export type ResponseHistoryKind = "milestone" | "action" | "decision";

/** One entry of the incident's response history: a milestone, a recorded action or a recorded decision. */
export type ResponseHistoryEntry = {
	key: string;
	kind: ResponseHistoryKind;
	/** The milestone kind, the action kind, or "Decision". */
	label: string;
	/** What was done or decided; milestones have none. */
	title: string | undefined;
	at: string;
	description: string | undefined;
	/** Who recorded it, or where it came from. */
	recordedBy: string | undefined;
	/** What is recorded about its result: a failed mitigation, or an action stated as a fix. */
	result: string | undefined;
	marker: string;
	/** Set on milestones, which can be edited. */
	milestone: IncidentMilestone | undefined;
};

const milestoneMarkers = {
	impact: "bg-status-danger-foreground",
	detection: "bg-border",
	investigation: "bg-border",
	mitigation: "bg-status-warning-foreground",
	resolution: "bg-status-neutral-foreground",
} satisfies Record<IncidentMilestoneAttributes["kind"], string>;

const kindOrder: Record<ResponseHistoryKind, number> = { milestone: 0, action: 1, decision: 2 };

function milestoneSource(attributes: IncidentMilestoneAttributes) {
	// The API returns null for milestones without a user, despite the generated type.
	const userName = attributes.user?.attributes?.name;
	if (userName) {
		return `by ${userName}`;
	}
	const source = attributes.source;
	if (source) {
		return `from ${source.charAt(0).toUpperCase()}${source.slice(1)}`;
	}
	return undefined;
}

function milestoneEntries(milestones: IncidentMilestone[]): ResponseHistoryEntry[] {
	const failed = failedMitigationIds(milestones);
	return milestones.map((milestone) => {
		const attributes = milestone.attributes;
		let result: string | undefined;
		if (failed.has(milestone.id)) {
			result = "Mitigation failed";
		}
		return {
			key: `milestone:${milestone.id}`,
			kind: "milestone",
			label: milestoneLabels[attributes.kind] ?? "Milestone",
			title: undefined,
			at: attributes.timestamp,
			description: attributes.description.trim() || undefined,
			recordedBy: milestoneSource(attributes),
			result,
			marker: milestoneMarkers[attributes.kind] ?? "bg-border",
			milestone,
		};
	});
}

function actionEntries(actions: SituationAction[]): ResponseHistoryEntry[] {
	return actions.map((action) => {
		const attributes = action.attributes;
		return {
			key: `action:${action.id}`,
			kind: "action",
			label: incidentActionKindLabel(attributes.kind),
			title: attributes.title,
			at: attributes.occurredAt,
			description: attributes.body?.trim() || undefined,
			recordedBy: incidentActionSource(attributes),
			result: incidentActionResult(attributes.remedialIntent),
			marker: "bg-status-info-foreground",
			milestone: undefined,
		};
	});
}

function decisionEntries(decisions: SystemAnalysisEntry[]): ResponseHistoryEntry[] {
	return decisions.map((decision) => {
		const attributes = decision.attributes;
		let recordedBy: string | undefined;
		const authorName = attributes.author?.attributes?.name;
		if (authorName) {
			recordedBy = `by ${authorName}`;
		}
		return {
			key: `decision:${decision.id}`,
			kind: "decision",
			label: "Decision",
			title: attributes.title,
			// A decision recorded without a time is placed when it was recorded.
			at: attributes.occurredAt ?? attributes.createdAt,
			description: attributes.body?.trim() || undefined,
			recordedBy,
			result: undefined,
			marker: "bg-foreground",
			milestone: undefined,
		};
	});
}

/**
 * The incident's milestones, recorded actions and recorded decisions, oldest first. Entries at the same time are
 * ordered milestones, then actions, then decisions.
 */
export function responseHistory(
	milestones: IncidentMilestone[],
	actions: SituationAction[],
	decisions: SystemAnalysisEntry[]
): ResponseHistoryEntry[] {
	const entries = [
		...milestoneEntries(milestones),
		...actionEntries(actions),
		...decisionEntries(decisions),
	];
	return entries.sort((left, right) => {
		const byTime = Date.parse(left.at) - Date.parse(right.at);
		if (byTime !== 0) {
			return byTime;
		}
		const byKind = kindOrder[left.kind] - kindOrder[right.kind];
		if (byKind !== 0) {
			return byKind;
		}
		if (left.key < right.key) {
			return -1;
		}
		if (left.key > right.key) {
			return 1;
		}
		return 0;
	});
}
