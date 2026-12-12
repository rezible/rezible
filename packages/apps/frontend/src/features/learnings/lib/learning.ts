import type { OperationalLearningAttributes } from "$lib/api";
import type { StatusPresentation } from "$components/common/status-badge/status";

import RiArchiveLine from "remixicon-svelte/icons/archive-line";
import RiCheckboxCircleLine from "remixicon-svelte/icons/checkbox-circle-line";
import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";
import RiHistoryLine from "remixicon-svelte/icons/history-line";
import RiQuestionLine from "remixicon-svelte/icons/question-line";

export type LearningKind = OperationalLearningAttributes["kind"];

export const LEARNING_KINDS: readonly LearningKind[] = [
	"caveat",
	"failure_pattern",
	"verified_resolution",
	"expected_behavior",
	"procedure",
	"note",
];

/** The longest body a learning may have, in characters. */
export const LEARNING_BODY_MAX_LENGTH = 2000;

export function learningKindLabel(kind: LearningKind) {
	switch (kind) {
		case "caveat":
			return "Caveat";
		case "failure_pattern":
			return "Failure pattern";
		case "verified_resolution":
			return "Verified resolution";
		case "expected_behavior":
			return "Expected behaviour";
		case "procedure":
			return "Procedure";
		case "note":
			return "Note";
	}
}

export function learningOriginLabel(origin: OperationalLearningAttributes["origin"]) {
	switch (origin) {
		case "observed":
			return "Observed";
		case "inferred":
			return "Inferred";
		case "human":
			return "Written by a person";
	}
}

/**
 * The learning's one health state. An inactive learning is only its status; an active one is disputed before
 * unconfirmed, since a dispute is the strongest reason to doubt it.
 */
export function learningHealth(attributes: OperationalLearningAttributes): StatusPresentation {
	if (attributes.status === "retired") {
		return {
			label: "Retired",
			tone: "neutral",
			icon: RiArchiveLine,
			description: attributes.retiredReason,
		};
	}
	if (attributes.status === "superseded") {
		return { label: "Superseded", tone: "neutral", icon: RiHistoryLine };
	}
	if (attributes.disputedAt) {
		return {
			label: "Disputed",
			tone: "danger",
			icon: RiErrorWarningLine,
			description: "Evidence arrived that contradicts it.",
		};
	}
	if (!attributes.confirmedAt) {
		return { label: "Unconfirmed", tone: "info", icon: RiQuestionLine };
	}
	return { label: "Confirmed", tone: "success", icon: RiCheckboxCircleLine };
}

/** Where the learning applies: one environment, or every environment. */
export function learningScopeLabel(attributes: OperationalLearningAttributes) {
	const environment = attributes.environment;
	if (!environment) {
		return "All environments";
	}
	if (environment.attributes) {
		return environment.attributes.displayName;
	}
	return "One environment";
}
