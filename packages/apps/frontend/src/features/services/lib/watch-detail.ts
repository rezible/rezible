import type {
	WatchAttributes,
	WatchCheckResult,
	WatchDetail,
	WatchFinding,
	WatchOverlap,
	WatchThresholds,
} from "$lib/api";

type BadgeVariant = "default" | "secondary" | "destructive" | "outline";

export type WatchStatusLabel = {
	label: string;
	variant: BadgeVariant;
};

// The watch's current assessment. A shadow watch records a regression and sends no notice.
export function watchStatusLabel(status: WatchAttributes["status"]): WatchStatusLabel {
	switch (status) {
		case "regression":
			return { label: "Regression", variant: "destructive" };
		case "recovered":
			return { label: "Recovered", variant: "default" };
		case "recovery_unverified":
			return { label: "Recovery unverified", variant: "destructive" };
		case "clear":
			return { label: "Clear", variant: "default" };
		case "unassessable":
			return { label: "Unassessable", variant: "outline" };
		default:
			return { label: "Watching", variant: "secondary" };
	}
}

// Which phases the windows were placed from, and what arrived after. The windows stay as created: a start
// that arrives after a finish-only watch changes no bucket. A standalone watch evaluates from its start to its end.
export function windowLabel(attributes: WatchAttributes): string {
	switch (attributes.windowKind) {
		case "start_and_finish":
			return "From start to an hour after finish";
		case "finish_only":
			if (attributes.deployment?.startedAt) {
				return "Before finish; the start arrived later and the windows were kept";
			}
			return "Before finish; the baseline may include rollout traffic";
		case "start_only":
			if (attributes.evaluationProvisional) {
				return "Finish unknown; provisional evaluation end";
			}
			return "From start; the finish arrived later and finalized the evaluation";
		default:
			return "From the watch's start to its end";
	}
}

type BucketStatus = WatchCheckResult["assessment"]["status"];

const bucketStatusLabels: Record<BucketStatus, string> = {
	clear: "Clear",
	qualifying: "Qualifying",
	recovered: "Recovered",
	elevated: "Elevated",
	inadequate_traffic: "Low traffic",
	missing: "Missing",
	error: "Error",
};

export function bucketStatusLabel(status: BucketStatus): string {
	return bucketStatusLabels[status];
}

const reasonTexts: Record<string, string> = {
	no_request_series: "The request query returned no series",
	invalid_samples: "A query returned a negative or non-finite count",
	low_bucket_traffic: "Too few requests in the bucket",
	low_baseline_traffic: "Too few requests in the baseline hour",
	baseline_unavailable: "No baseline bucket could be read",
	read_limit: "The watch used its read limit",
	datasource_changed: "The installation reads another datasource",
	not_verified: "The watch was not verified",
	installation_unavailable: "The metrics installation was unavailable",
	integration_removed: "The metrics installation was removed",
	stale_datasource: "The watch was verified against another datasource",
	timeout: "The read timed out",
	response_too_large: "The response was too large",
	provider_rejected: "The provider rejected the query",
	provider_unavailable: "The provider was unavailable",
};

export function bucketReasonText(reason: string | undefined): string {
	if (!reason) {
		return "";
	}
	return reasonTexts[reason] ?? reason;
}

export function overlapPositionText(position: WatchOverlap["position"]): string {
	switch (position) {
		case "baseline":
			return "deployed inside this baseline";
		case "evaluation":
			return "deployed during this evaluation";
		case "after_evaluation":
			return "deployed after this evaluation, with a baseline reaching back into it";
		default:
			return "watched into this baseline";
	}
}

// The thresholds in the words of the default rules.
export function thresholdsText(t: WatchThresholds): string {
	const points = (t.minRateIncrease * 100).toFixed(1);
	return (
		`A ${t.bucketMinutes}-minute bucket qualifies with ≥ ${t.minBaselineRequests} baseline requests, ` +
		`≥ ${t.minBucketRequests} requests, ≥ ${t.minBucketErrors} errors, and an error rate ≥ +${points} pp and ` +
		`≥ ${t.minRateRatio}× the baseline. ${t.confirmationBuckets} qualifying buckets in a row confirm a regression. ` +
		`A regression recovers after ${t.recoveryBuckets} buckets in a row with ≥ ${t.minBucketRequests} requests and an ` +
		`error rate ≤ ${t.recoveryRateRatio}× the baseline or +${(t.recoveryRateIncrease * 100).toFixed(1)} pp, ` +
		`whichever is higher; ${t.recoveryCapMinutes / 60} hours after confirmation it is unverified.`
	);
}

const suppressionTexts: Record<NonNullable<WatchFinding["suppressionReason"]>, string> = {
	standalone_watch: "a standalone watch sends no notice",
	shadow_watch: "shadow mode sent no notice",
	definition_disabled: "the definition was disabled, so no notice was sent",
	definition_shadow: "the definition was in shadow mode, so no notice was sent",
};

/**
 * The notice decision recorded when the watch first confirmed a regression. Later changes to the definition do not
 * change it.
 */
export function noticeText(finding: WatchFinding | undefined): string {
	if (!finding) {
		return "no notice was decided";
	}
	if (finding.notice === "allowed") {
		return "a notice was allowed";
	}
	return finding.suppressionReason ? suppressionTexts[finding.suppressionReason] : "no notice was sent";
}

/**
 * What a confirmed regression led to: the notice decided when it was first confirmed, and the watch's current
 * assessment of its recovery. `clock` formats a time.
 */
export function confirmationOutcomeText(detail: WatchDetail, clock: (value: string) => string): string {
	const attributes = detail.attributes;
	const notice = noticeText(detail.finding);
	switch (attributes.status) {
		case "recovered":
			return `${notice}; it recovered by ${clock(attributes.regressionFinishedAt ?? "")}`;
		case "recovery_unverified":
			return `${notice}; recovery unverified, not seen to recover by ${clock(attributes.regressionFinishedAt ?? "")}`;
		default:
			return `${notice}; watching for recovery until ${clock(attributes.recoveryEndsAt ?? "")}`;
	}
}
