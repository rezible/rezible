import type {
	AutoWatchDefinition,
	AutoWatchLabelMatcher,
	AutoWatchReadEstimate,
	AutoWatchVerification,
	WatchCheckConfig,
	WatchErrorRatioRead,
} from "$lib/api";

export type WatchStatus = "disabled" | "verified" | "needs_attention" | "failed" | "unverified";

export type WatchStatusView = {
	status: WatchStatus;
	label: string;
	variant: "default" | "secondary" | "destructive" | "outline";
	description: string;
};

// A disabled watch reads nothing whatever its verification. Otherwise a watch reads only once its current
// definition passed verification.
export function watchStatus(definition: AutoWatchDefinition): WatchStatusView {
	const attributes = definition.attributes;
	if (attributes.disabledAt) {
		return {
			status: "disabled",
			label: "Disabled",
			variant: "outline",
			description: "An admin disabled it, or its environment was archived.",
		};
	}
	if (attributes.verifiedAt && attributes.readEligibility !== "eligible") {
		return {
			status: "needs_attention",
			label: "Needs attention",
			variant: "destructive",
			description: eligibilityText(attributes.readEligibility),
		};
	}
	if (attributes.verifiedAt) {
		return {
			status: "verified",
			label: "Verified",
			variant: "default",
			description: "Shadow mode: deployments will be compared without sending notices.",
		};
	}
	if (attributes.verification && !attributes.verification.verified) {
		return {
			status: "failed",
			label: "Verification failed",
			variant: "destructive",
			description: "The watch reads nothing until its definition verifies.",
		};
	}
	return {
		status: "unverified",
		label: "Not verified",
		variant: "secondary",
		description: "The watch reads nothing until its definition verifies.",
	};
}

// Why a verified watch reads nothing now.
function eligibilityText(eligibility: AutoWatchDefinition["attributes"]["readEligibility"]): string {
	switch (eligibility) {
		case "stale_datasource":
			return "The installation reads another datasource than the watch was verified against. Verify it again.";
		case "installation_unavailable":
			return "The metrics installation has no metrics datasource. Choose another.";
		case "integration_removed":
			return "The metrics installation was removed. Choose another.";
		default:
			return "The watch reads nothing until it verifies again.";
	}
}

export function verificationFailureText(verification: AutoWatchVerification): string {
	const detail = verification.failureDetail ?? "";
	switch (verification.failure) {
		case "no_request_series":
			return "The request query matched no series with requests in the last hour.";
		case "error_label_absent":
			return `No matched request series carries all the error labels: ${detail}.`;
		case "unknown_error_metric":
			return `The installation has no series of "${detail}".`;
		case "invalid_samples":
			return "The installation returned a negative or non-finite count.";
		case "read_failed":
			return `A verification read failed: ${readFailureText(detail)}`;
		default:
			return "";
	}
}

function readFailureText(reason: string): string {
	switch (reason) {
		case "timeout":
			return "the read timed out.";
		case "response_too_large":
			return "the response was too large.";
		case "provider_rejected":
			return "the metrics provider rejected the query.";
		default:
			return "the metrics provider was unavailable.";
	}
}

export function readEstimateText(estimate: AutoWatchReadEstimate): string {
	return `about ${estimate.perDeployment} metric reads per deployment, ${estimate.perRolloutBucket} more per ${estimate.bucketMinutes} minutes of rollout`;
}

export function formatErrorRate(rate: number | undefined): string {
	if (rate === undefined) {
		return "No requests";
	}
	return `${(rate * 100).toFixed(2)}%`;
}

export type MatcherDraft = { label: string; op: AutoWatchLabelMatcher["op"]; value: string };

export type WatchForm = {
	title: string;
	reasoning: string;
	environmentId: string;
	integrationId: string;
	requestMetric: string;
	serviceMatchers: MatcherDraft[];
	errorKind: WatchErrorRatioRead["errorKind"];
	errorMatchers: MatcherDraft[];
	errorMetric: string;
};

export function emptyMatcher(): MatcherDraft {
	return { label: "", op: "eq", value: "" };
}

export function emptyWatchForm(): WatchForm {
	return {
		title: "",
		reasoning: "",
		environmentId: "",
		integrationId: "",
		requestMetric: "",
		serviceMatchers: [emptyMatcher()],
		errorKind: "label_match",
		errorMatchers: [{ label: "status", op: "regex", value: "5.." }],
		errorMetric: "",
	};
}

function draftMatchers(matchers: AutoWatchLabelMatcher[]): MatcherDraft[] {
	return matchers.map((matcher) => ({ label: matcher.label, op: matcher.op, value: matcher.value }));
}

export function watchFormFromDefinition(definition: AutoWatchDefinition): WatchForm {
	const attributes = definition.attributes;
	const form = emptyWatchForm();
	form.title = attributes.title;
	form.reasoning = attributes.reasoning;
	form.environmentId = attributes.scope.environmentId ?? "";

	const read = attributes.check.providerRead;
	if (!read) {
		return form;
	}
	form.integrationId = read.integrationId;
	const errorRatio = read.errorRatio;
	if (errorRatio) {
		form.requestMetric = errorRatio.requestMetric;
		form.serviceMatchers = draftMatchers(errorRatio.serviceMatchers);
		form.errorKind = errorRatio.errorKind;
		form.errorMatchers = draftMatchers(errorRatio.errorMatchers);
		form.errorMetric = errorRatio.errorMetric;
	}
	return form;
}

// Rows left blank are dropped, so an empty row added by mistake does not fail validation.
function matchersFromDrafts(drafts: MatcherDraft[]): AutoWatchLabelMatcher[] {
	const matchers: AutoWatchLabelMatcher[] = [];
	for (const draft of drafts) {
		const label = draft.label.trim();
		if (label === "" && draft.value === "") {
			continue;
		}
		matchers.push({ label, op: draft.op, value: draft.value });
	}
	return matchers;
}

// The form builds an error ratio read of the chosen installation. It sends only the fields its error kind uses.
export function checkFromForm(form: WatchForm): WatchCheckConfig {
	const errorRatio: WatchErrorRatioRead = {
		requestMetric: form.requestMetric.trim(),
		serviceMatchers: matchersFromDrafts(form.serviceMatchers),
		errorKind: form.errorKind,
		errorMatchers: [],
		errorMetric: "",
	};
	if (form.errorKind === "label_match") {
		errorRatio.errorMatchers = matchersFromDrafts(form.errorMatchers);
	} else {
		errorRatio.errorMetric = form.errorMetric.trim();
	}
	return {
		kind: "provider_read",
		providerRead: { integrationId: form.integrationId, read: "error_ratio", errorRatio },
	};
}
