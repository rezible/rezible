import type {
	InvestigationAttributes,
	SituationAttributes,
	SituationIncident,
	SituationSummaryAttributes,
} from "$lib/api";
import type { StatusPresentation } from "$components/common/status-badge/status";

import RiArchiveLine from "remixicon-svelte/icons/archive-line";
import RiCheckboxCircleLine from "remixicon-svelte/icons/checkbox-circle-line";
import RiCloseCircleLine from "remixicon-svelte/icons/close-circle-line";
import RiDraftLine from "remixicon-svelte/icons/draft-line";
import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";
import RiFlagLine from "remixicon-svelte/icons/flag-line";
import RiHistoryLine from "remixicon-svelte/icons/history-line";
import RiEyeLine from "remixicon-svelte/icons/eye-line";
import RiHourglassLine from "remixicon-svelte/icons/hourglass-line";
import RiLoader4Line from "remixicon-svelte/icons/loader-4-line";
import RiPauseCircleLine from "remixicon-svelte/icons/pause-circle-line";
import RiQuestionLine from "remixicon-svelte/icons/question-line";
import RiStopCircleLine from "remixicon-svelte/icons/stop-circle-line";
import RiTimeLine from "remixicon-svelte/icons/time-line";
import RiVolumeMuteLine from "remixicon-svelte/icons/volume-mute-line";

const LONG_RUNNING_AFTER_MS = 24 * 60 * 60 * 1000;

/** How long an investigation's conversation history, and the provider reads it cited, are kept. */
export const TRANSCRIPT_RETENTION = "90 days";

/** Shown in place of the controls that continue an investigation whose conversation history was removed. */
export const TRANSCRIPT_PRUNED_MESSAGE = `This conversation's history was removed ${TRANSCRIPT_RETENTION} after its last update, so it can't continue.`;

/** The pending evidence line while the budget is used: no automatic update can start. */
const BUDGET_PAUSED_MESSAGE = "Automatic updates paused: the monthly investigation budget is used.";

export function closeReasonLabel(reason: SituationAttributes["closeReason"]) {
	switch (reason) {
		case "closed":
			return "Closed by a person";
		case "stabilized":
			return "Signals stopped";
		case "expired":
			return "Expired while watching";
		case "merged":
			return "Merged";
		case "dismissed":
			return "Dismissed";
		default:
			return undefined;
	}
}

export type SituationMergeLink = { label: string; ref: string };

/** Where a merged situation went: "Merged into SIT-123", and the reference to link to. */
export function mergedIntoLink(attributes: SituationAttributes): SituationMergeLink | undefined {
	const target = attributes.mergedInto;
	if (!target) {
		return undefined;
	}
	return { label: `Merged into ${target.reference}`, ref: target.reference };
}

export function muteReasonLabel(reason: SituationAttributes["muteReason"]) {
	switch (reason) {
		case "not_noteworthy":
			return "Not noteworthy";
		case "expected":
			return "Expected";
		default:
			return undefined;
	}
}

/** Closed, then muted, then raised, otherwise watching. Investigation existence is not a status. */
export function situationStatus(attributes: SituationSummaryAttributes): StatusPresentation {
	if (attributes.closedAt) {
		return {
			label: "Closed",
			tone: "neutral",
			icon: RiArchiveLine,
			description: closeReasonLabel(attributes.closeReason),
		};
	}

	if (attributes.mutedAt) {
		return {
			label: "Muted",
			tone: "neutral",
			icon: RiVolumeMuteLine,
			description: muteReasonLabel(attributes.muteReason),
		};
	}

	return situationStageStatus(attributes.stage);
}

/** Status from the stage alone, for references such as links that carry no close or mute details. */
export function situationStageStatus(stage: SituationAttributes["stage"]): StatusPresentation {
	switch (stage) {
		case "closed":
			return { label: "Closed", tone: "neutral", icon: RiArchiveLine };
		case "raised":
			return { label: "Raised", tone: "warning", icon: RiFlagLine };
		default:
			return { label: "Watching", tone: "neutral", icon: RiEyeLine };
	}
}

/** Marks an open, unmuted situation raised more than a day ago. */
export function longRunningStatus(
	attributes: SituationSummaryAttributes,
	now: number
): StatusPresentation | undefined {
	if (attributes.closedAt || attributes.mutedAt || !attributes.raisedAt) {
		return undefined;
	}

	const raisedAt = Date.parse(attributes.raisedAt);
	if (Number.isNaN(raisedAt) || now - raisedAt <= LONG_RUNNING_AFTER_MS) {
		return undefined;
	}

	return {
		label: "Long-running",
		tone: "warning",
		icon: RiHistoryLine,
		description: "Close it if the noteworthy activity is over",
	};
}

/**
 * The hold deadline while it still protects an open situation. The backend keeps expired deadlines, so a
 * deadline at or before `now` is no hold.
 */
export function activeHoldUntil(attributes: SituationAttributes, now: number): string | undefined {
	if (attributes.closedAt || !attributes.holdUntil) {
		return undefined;
	}
	if (Date.parse(attributes.holdUntil) <= now) {
		return undefined;
	}
	return attributes.holdUntil;
}

export type SituationTime = { label: string; at: string; reason?: string };

export const FIRST_OBSERVATION_LABEL = "First observation";
export const RAISED_LABEL = "Raised";
export const WATCHING_SINCE_LABEL = "Watching since";

/**
 * The one time a situation list row shows: the time that describes its current state, with the reason for a
 * mute or close.
 */
export function situationRowTime(attributes: SituationSummaryAttributes): SituationTime {
	if (attributes.closedAt) {
		return {
			label: "Closed",
			at: attributes.closedAt,
			reason: closeReasonLabel(attributes.closeReason),
		};
	}
	if (attributes.mutedAt) {
		return {
			label: "Muted",
			at: attributes.mutedAt,
			reason: muteReasonLabel(attributes.muteReason),
		};
	}
	if (attributes.raisedAt) {
		return { label: RAISED_LABEL, at: attributes.raisedAt };
	}
	return { label: WATCHING_SINCE_LABEL, at: attributes.createdAt };
}

export function investigationRunStatus(attributes?: InvestigationAttributes): StatusPresentation {
	switch (attributes?.activeTurn?.status) {
		case "queued":
			return { label: "Queued", tone: "neutral", icon: RiTimeLine };
		case "running":
			return { label: "Running", tone: "info", icon: RiLoader4Line };
	}

	switch (attributes?.latestTurn?.status) {
		case "completed":
			return { label: "Completed", tone: "success", icon: RiCheckboxCircleLine };
		case "failed":
			return {
				label: "Failed",
				tone: "danger",
				icon: RiErrorWarningLine,
				description: "The investigation failed.",
			};
		case "aborted":
			return {
				label: "Stopped",
				tone: "neutral",
				icon: RiStopCircleLine,
				description: "The investigation was stopped.",
			};
		default:
			return { label: "Not started", tone: "neutral", icon: RiTimeLine };
	}
}

export type InvestigationUpdateNotice = {
	status: StatusPresentation;
	message: string;
	/** Shown after the message, as a time. */
	at?: string;
	/** Ends the message after its time. */
	messageEnd?: string;
	/** Pending evidence changes, shown under the headline unless they are the headline. */
	pendingMessage?: string;
	offerUpdate: boolean;
	/** Set when the investigation can no longer continue, in place of its continuation controls. */
	prunedMessage?: string;
	/** Set while the investigation budget is used: the continuation controls are disabled and this says why. */
	budgetMessage?: string;
};

function evidenceChanges(count: number) {
	if (count === 1) {
		return "1 evidence change";
	}
	return `${count} evidence changes`;
}

function pendingEvidenceMessage(attributes: InvestigationAttributes, budgetUsed: boolean) {
	const pending = attributes.pendingEvidenceRevisions;
	if (pending <= 0) {
		return undefined;
	}
	if (budgetUsed) {
		return BUDGET_PAUSED_MESSAGE;
	}
	if (attributes.automaticUpdatesPaused) {
		return `Automatic updates paused. ${evidenceChanges(pending)} not yet reflected.`;
	}
	return `${evidenceChanges(pending)} not yet reflected.`;
}

/**
 * Why an investigation of a never-raised situation may not reflect its evidence: it waits while the situation
 * is watched, and closing does not bring it up to date.
 */
export type HeldInvestigation = "watching" | "closed";

/**
 * Whether the investigation's account reflects the current evidence: updating, then a failed or stopped last
 * update, then paused or pending evidence changes, otherwise up to date. Undefined before the first turn.
 * Whenever no turn is queued or running, pending evidence changes are shown and can be updated now. A failure
 * after a shown report is the latest update's; without one, the investigation's. The investigation of a
 * never-raised situation is never up to date: it reflects evidence as of a time, and while the situation is
 * watched it is brought up to date when the situation is raised. The budget's message, set while the investigation budget is used, is carried unless the investigation can no
 * longer continue.
 */
export function investigationUpdateNotice(
	attributes: InvestigationAttributes | undefined,
	reported: boolean,
	held: HeldInvestigation | undefined,
	budgetUsedMessage?: string
): InvestigationUpdateNotice | undefined {
	if (!attributes) {
		return undefined;
	}

	let prunedMessage: string | undefined;
	let budgetMessage: string | undefined;
	if (attributes.transcriptPrunedAt) {
		prunedMessage = TRANSCRIPT_PRUNED_MESSAGE;
	} else {
		budgetMessage = budgetUsedMessage;
	}

	const run = investigationRunStatus(attributes);
	if (attributes.state === "in_progress") {
		return {
			status: run,
			message: "Updating. Findings and the report change as they are published.",
			offerUpdate: false,
			budgetMessage,
		};
	}

	const pendingMessage = pendingEvidenceMessage(attributes, !!budgetMessage);
	const offerUpdate = pendingMessage !== undefined && !prunedMessage;
	const latestTurn = attributes.latestTurn;
	if (attributes.state === "failed") {
		let message = "The investigation failed";
		if (reported) {
			message = "The latest update failed";
		}
		return {
			status: run,
			...turnTimeSentence(message, latestTurn?.finishedAt),
			pendingMessage,
			offerUpdate,
			prunedMessage,
			budgetMessage,
		};
	}
	if (attributes.state === "stopped") {
		return {
			status: run,
			...turnTimeSentence("The investigation was stopped", latestTurn?.finishedAt),
			pendingMessage,
			offerUpdate,
			prunedMessage,
			budgetMessage,
		};
	}

	if (pendingMessage) {
		if (attributes.automaticUpdatesPaused || budgetMessage) {
			return {
				status: { label: "Paused", tone: "warning", icon: RiPauseCircleLine },
				message: pendingMessage,
				pendingMessage,
				offerUpdate,
				prunedMessage,
				budgetMessage,
			};
		}
		return {
			status: { label: "Pending", tone: "neutral", icon: RiHourglassLine },
			message: pendingMessage,
			pendingMessage,
			offerUpdate,
			prunedMessage,
			budgetMessage,
		};
	}

	if (!latestTurn) {
		return undefined;
	}
	if (held) {
		let messageEnd = ".";
		if (held === "watching") {
			messageEnd = ". It is brought up to date when the situation is raised.";
		}
		return {
			status: run,
			message: "Reflects evidence as of",
			at: attributes.evidenceCurrentAsOf,
			messageEnd,
			offerUpdate: false,
			prunedMessage,
			budgetMessage,
		};
	}
	return {
		status: run,
		message: "Up to date with evidence as of",
		at: attributes.evidenceCurrentAsOf,
		offerUpdate: false,
		prunedMessage,
		budgetMessage,
	};
}

/** "<lead> at <time>.", or "<lead>." when the time is unknown. */
function turnTimeSentence(lead: string, finishedAt: string | undefined) {
	if (!finishedAt) {
		return { message: `${lead}.` };
	}
	return { message: `${lead} at`, at: finishedAt, messageEnd: "." };
}

export type InvestigationLine = {
	/** The sentence, up to the time it names, if any. */
	message: string;
	at?: string;
	/** Ends the sentence after its time. */
	messageEnd?: string;
};

/**
 * What the investigation did, when there is no report to show: a started investigation's state, as the
 * backend reports it, otherwise why it did not start. A closed situation's sentence is led by "Closed without a
 * report.", unless the investigation is still in progress.
 */
export function investigationLine(
	situation: SituationAttributes,
	investigation: InvestigationAttributes | undefined
): InvestigationLine {
	let line: InvestigationLine;
	if (situation.investigationId) {
		const started = startedLine(investigation);
		if (!started) {
			return { message: "In progress." };
		}
		line = started;
	} else {
		line = { message: notStartedSentence(situation) };
	}

	if (situation.closedAt) {
		return { ...line, message: `Closed without a report. ${line.message}` };
	}
	return line;
}

/** The sentence for a started investigation's state, or undefined while it is in progress or loading. */
function startedLine(investigation: InvestigationAttributes | undefined): InvestigationLine | undefined {
	const finishedAt = investigation?.latestTurn?.finishedAt;
	switch (investigation?.state) {
		case "failed":
			return turnTimeSentence("The investigation failed", finishedAt);
		case "stopped":
			return turnTimeSentence("The investigation was stopped", finishedAt);
		case "no_report":
			if (!finishedAt) {
				return { message: "The investigation finished without a report." };
			}
			return {
				message: "The investigation finished at",
				at: finishedAt,
				messageEnd: " without a report.",
			};
		default:
			return undefined;
	}
}

/** Said of an open, unmuted candidate without an investigation, beside "Start investigation". */
export const CANDIDATE_NOT_INVESTIGATED_MESSAGE =
	"Rezible is watching this. It investigates before raising only for critical alerts. You can start an investigation without raising it.";

/**
 * Why no investigation started; the investigation budget words its own reason. An open candidate can be
 * investigated without raising it.
 */
function notStartedSentence(situation: SituationAttributes) {
	switch (situation.investigationNotStartedReason) {
		case "budget":
			return "Not started.";
		case "automatic_limit":
			return "Not started: Rezible had reached its hourly limit of automatic investigations.";
	}
	if (situation.mutedAt) {
		return "Not started: the situation is muted.";
	}
	if (situation.stage === "candidate") {
		return CANDIDATE_NOT_INVESTIGATED_MESSAGE;
	}
	return "Not started.";
}

export function hypothesisStatus(status: string): StatusPresentation {
	switch (status) {
		case "open":
			return { label: "Open", tone: "neutral", icon: RiQuestionLine };
		case "supported":
			return { label: "Supported", tone: "success", icon: RiCheckboxCircleLine };
		case "disproven":
			return { label: "Disproven", tone: "neutral", icon: RiCloseCircleLine };
		case "inconclusive":
			return { label: "Inconclusive", tone: "warning", icon: RiQuestionLine };
		default:
			return { label: "Unknown", tone: "neutral", icon: RiQuestionLine };
	}
}

export const provisionalStatus: StatusPresentation = {
	label: "Provisional",
	tone: "info",
	icon: RiDraftLine,
	description: "Published by an investigation turn that has not finished",
};

export const followUpPendingStatus: StatusPresentation = {
	label: "Follow-up pending",
	tone: "warning",
	icon: RiHourglassLine,
};

export const invalidatedStatus: StatusPresentation = {
	label: "Invalidated",
	tone: "neutral",
	icon: RiCloseCircleLine,
	description: "A later finding invalidates this one.",
};

/** Run action messages: starting an update for pending evidence and retrying a failed turn. */
export const RETRY_REQUESTED_MESSAGE = "Retry requested.";
export const RETRY_STATUS_REFRESH_FAILED_MESSAGE = "Investigation status could not be refreshed. Try again.";

export function updateFailedMessage(detail?: string) {
	return detail ?? "The update could not be started.";
}

/** Why a retry request failed, while the investigation's state refreshes. */
export function retryFailedMessage(conflict: boolean, detail?: string) {
	if (conflict) {
		return "Execution changed while retrying. Current investigation state is being refreshed.";
	}
	const message = detail ?? "The retry request could not be confirmed.";
	return `${message} Current state is being refreshed before another retry is offered.`;
}

/** The state could not be refreshed after a retry request, whether or not it was accepted. */
export function retryUnconfirmedMessage(accepted: boolean) {
	if (accepted) {
		return "Retry was accepted, but the current state could not be confirmed. Refresh status to continue.";
	}
	return "Current investigation state could not be refreshed. Refresh status before retrying again.";
}

/** The message once the state refreshed after a retry request; none when the retry was accepted. */
export function retryRefreshedMessage(accepted: boolean, conflict: boolean) {
	if (accepted) {
		return "";
	}
	if (conflict) {
		return "Execution changed while retrying. Current investigation state has been refreshed.";
	}
	return "Retry response was uncertain. Current investigation state has been refreshed.";
}
