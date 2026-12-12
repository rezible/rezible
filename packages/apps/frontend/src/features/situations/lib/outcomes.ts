import type {
	ListSituationOutcomesResponseBody,
	SituationAction,
	SituationActionAttributes,
	SituationAttributes,
	SituationOutcomeAttributes,
} from "$lib/api";
import type { StatusPresentation } from "$components/common/status-badge/status";

import RiCheckboxCircleLine from "remixicon-svelte/icons/checkbox-circle-line";
import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";
import RiQuestionLine from "remixicon-svelte/icons/question-line";

export type ActionKind = SituationActionAttributes["kind"];
export type RecoveryVerdict = SituationOutcomeAttributes["recoveryVerdict"];

export const ACTION_KIND_OPTIONS: { value: ActionKind; label: string }[] = [
	{ value: "manual", label: "Manual intervention" },
	{ value: "rollback", label: "Rollback" },
	{ value: "deploy", label: "Deploy" },
	{ value: "config", label: "Configuration change" },
	{ value: "other", label: "Other" },
];

/** The verdicts a responder can state. */
export const STATED_VERDICT_OPTIONS: { value: RecoveryVerdict; label: string }[] = [
	{ value: "recovered", label: "Recovered" },
	{ value: "unchanged_or_worse", label: "Not recovered" },
	{ value: "unknown", label: "Unknown" },
];

function actionKindLabel(kind: ActionKind) {
	const option = ACTION_KIND_OPTIONS.find((candidate) => candidate.value === kind);
	if (!option) {
		return "Action";
	}
	return option.label;
}

/** One recorded action, as the situation page lists it. */
export type ActionRow = {
	id: string;
	title: string;
	kind: string;
	/** Who or what recorded it: an observed deployment, or the responder. */
	source: string;
	occurredAt: string;
	/** Why the action counts as a fix, when something recorded says it was. */
	remedial?: string;
	/** A responder can state that an action nothing records as a fix was one. */
	canMarkRemedial: boolean;
	subjects: string[];
};

function actionSource(attributes: SituationActionAttributes) {
	if (attributes.origin === "observed") {
		return "Observed deployment";
	}
	const name = attributes.author?.attributes?.name;
	if (name) {
		return `Recorded by ${name}`;
	}
	return "Recorded by a responder";
}

function remedialLabel(intent: SituationActionAttributes["remedialIntent"]) {
	switch (intent) {
		case "revert":
			return "Reverts a deployment";
		case "human_stated":
			return "Stated as a fix";
		default:
			return undefined;
	}
}

/** A situation merged into another takes its actions and outcome there. */
export function canRecordActions(situation: SituationAttributes) {
	return !situation.mergedInto;
}

export function actionRows(actions: SituationAction[], canRecord: boolean): ActionRow[] {
	return actions.map((action) => {
		const attributes = action.attributes;
		const subjects: string[] = [];
		for (const subject of attributes.subjects) {
			if (subject.label) {
				subjects.push(subject.label);
			}
		}
		return {
			id: action.id,
			title: attributes.title,
			kind: actionKindLabel(attributes.kind),
			source: actionSource(attributes),
			occurredAt: attributes.occurredAt,
			remedial: remedialLabel(attributes.remedialIntent),
			canMarkRemedial: canRecord && attributes.remedialIntent === "none",
			subjects,
		};
	});
}

export function recoveryStatus(verdict: RecoveryVerdict): StatusPresentation {
	switch (verdict) {
		case "recovered":
			return { label: "Recovered", tone: "success", icon: RiCheckboxCircleLine };
		case "unchanged_or_worse":
			return { label: "Not recovered", tone: "danger", icon: RiErrorWarningLine };
		default:
			return { label: "Recovery unknown", tone: "neutral", icon: RiQuestionLine };
	}
}

/**
 * Where a row's recovery verdict comes from: a watch measured it, a responder stated it, or nothing
 * has, so the outcomes API reports it unknown by default.
 */
export type OutcomeSource = "measured" | "stated" | "default";

export type OutcomeRow = {
	id: string;
	source: OutcomeSource;
	recovery: StatusPresentation;
	/** Who or what decided the verdict. */
	sourceLine: string;
	summary?: string;
	evaluatedAt?: string;
};

export type OutcomePanel = {
	rows: OutcomeRow[];
	/** Set while a watch measures the recovery and has not decided it. */
	pendingLine?: string;
	/** Whether a responder can state the recovery: nothing measures it. */
	canState: boolean;
	/** The stated verdict, to start the form from. */
	statedVerdict?: RecoveryVerdict;
	statedSummary?: string;
};

export function outcomePanel(
	situation: SituationAttributes,
	listed: ListSituationOutcomesResponseBody | undefined
): OutcomePanel {
	const panel: OutcomePanel = { rows: [], canState: false };
	if (!listed) {
		return panel;
	}

	const unwatched = listed.recoverySource === "stated" || listed.recoverySource === "default_unknown";
	panel.canState = unwatched && canRecordActions(situation);

	for (const outcome of listed.data) {
		const attributes = outcome.attributes;
		const measured = !!attributes.watchId;
		let sourceLine = "Stated by a responder";
		let source: OutcomeSource = "stated";
		if (measured) {
			sourceLine = "Measured by the watch";
			source = "measured";
		}
		let summary: string | undefined;
		if (attributes.summary) {
			summary = attributes.summary;
		}
		panel.rows.push({
			id: outcome.id,
			source,
			recovery: recoveryStatus(attributes.recoveryVerdict),
			sourceLine,
			summary,
			evaluatedAt: attributes.evaluatedAt,
		});
		if (!measured) {
			panel.statedVerdict = attributes.recoveryVerdict;
			panel.statedSummary = attributes.summary;
		}
	}

	if (listed.recoverySource === "watch_pending") {
		panel.pendingLine = "The watch is still following recovery.";
	}
	if (listed.recoverySource === "default_unknown" && listed.defaultRecoveryVerdict) {
		panel.rows.push({
			id: "default",
			source: "default",
			recovery: recoveryStatus(listed.defaultRecoveryVerdict),
			sourceLine: "No watch measures it and no responder has stated it",
		});
	}
	return panel;
}
