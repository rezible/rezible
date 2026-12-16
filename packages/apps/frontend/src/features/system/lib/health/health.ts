import RiCheckboxCircleLine from "remixicon-svelte/icons/checkbox-circle-line";
import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";
import RiHistoryLine from "remixicon-svelte/icons/history-line";
import RiQuestionLine from "remixicon-svelte/icons/question-line";

import type { StatusPresentation, StatusTone } from "$components/common/status-badge/status";
import type {
	AutoWatchLabelMatcher,
	AutoWatchVerification,
	EntityHealth,
	EntityHealthBindingPreview,
	EntityHealthBucket,
	EntityHealthCheck,
	EntityHealthCheckConfig,
	EntityHealthCost,
	EntityHealthEligibility,
	EntityHealthProfile,
	EntityHealthProfileView,
	SaveEntityHealthCheckInput,
	WatchErrorRatioRead,
} from "$lib/api";

import { timeDisplay, type TimeDisplaySettings } from "$lib/time-display.svelte";

import { emptyMatcher, type MatcherDraft } from "$features/system/lib/watches/watches";

export type HealthVerdict = EntityHealth["verdict"];

// The requests a bucket needs when a check leaves its floor at zero.
export const defaultMinRequests = 100;

const verdictPresentations: Record<HealthVerdict, { label: string; tone: StatusTone }> = {
	healthy: { label: "Healthy", tone: "success" },
	unhealthy: { label: "Unhealthy", tone: "danger" },
	unknown: { label: "Unknown", tone: "neutral" },
};

const verdictIcons = {
	healthy: RiCheckboxCircleLine,
	unhealthy: RiErrorWarningLine,
	unknown: RiQuestionLine,
};

/** The verdict that holds now, derived from fresh evidence. */
export function currentVerdictStatus(verdict: HealthVerdict): StatusPresentation {
	const presentation = verdictPresentations[verdict];
	return { label: presentation.label, tone: presentation.tone, icon: verdictIcons[verdict] };
}

/**
 * A verdict recorded at measurement time. It keeps the history icon and wording so it is never read as current
 * health.
 */
export function recordedVerdictStatus(verdict: HealthVerdict): StatusPresentation {
	const presentation = verdictPresentations[verdict];
	return {
		label: `Recorded ${presentation.label.toLowerCase()}`,
		tone: presentation.tone,
		icon: RiHistoryLine,
	};
}

const reasonTexts: Record<string, string> = {
	incomplete_range: "The provider returned an incomplete range",
	no_signal: "No request series",
	invalid_counts: "Negative, non-finite or impossible counts",
	insufficient_traffic: "Too few requests to judge",
	pending_confirmation: "A pass then a breach; the next pair confirms or clears it",
	possible_recovery: "A breach then a pass; possible recovery, not established",
	awaiting_first_sample: "Awaiting the first sample",
	expired: "The latest evidence expired",
	binding_revalidation_required: "The read needs a new preview and scope confirmation",
	unconfigured: "No health checks are configured",
	profile_disabled: "Polling is disabled",
	profile_retired: "The profile was retired when the entity was merged",
	environment_passive: "The environment is passive",
	environment_archived: "The environment is archived",
	no_checks: "The profile has no checks",
	timeout: "The read timed out",
	response_too_large: "The response was too large",
	provider_rejected: "The provider rejected the query",
	provider_unavailable: "The provider was unavailable",
};

export function healthReasonText(reason: string): string {
	return reasonTexts[reason] ?? reason;
}

// Reasons that apply to the whole profile: every check carries them, so they are stated once, unattributed.
const profileReasons = new Set([
	"unconfigured",
	"profile_disabled",
	"profile_retired",
	"environment_passive",
	"environment_archived",
	"no_checks",
]);

/**
 * Why the entity has its verdict: each breaching check first, then the reasons each undecided check gives, named by
 * check. Reasons that apply to the whole profile are stated once without a check's name.
 */
export function healthSummaryReasons(health: EntityHealth): string[] {
	const lines: string[] = [];
	for (const reason of health.reasons) {
		if (profileReasons.has(reason)) {
			lines.push(healthReasonText(reason));
		}
	}
	for (const status of health.checks) {
		if (status.verdict === "unhealthy") {
			lines.push(`${status.check.name}: Both recent buckets breach its rule`);
		}
	}
	for (const status of health.checks) {
		if (status.verdict !== "unknown") {
			continue;
		}
		for (const reason of status.reasons) {
			if (!profileReasons.has(reason)) {
				lines.push(`${status.check.name}: ${healthReasonText(reason)}`);
			}
		}
	}
	return [...new Set(lines)];
}

const invalidationTexts: Record<NonNullable<EntityHealthCheck["invalidation"]>, string> = {
	datasource_changed: "The installation now reads another datasource",
	segment_archived: "The check's segment was archived",
	integration_removed: "The metrics installation was removed",
	entity_merged: "The entity was merged",
};

export function invalidationText(invalidation: NonNullable<EntityHealthCheck["invalidation"]>): string {
	return invalidationTexts[invalidation];
}

export function coverageText(covered: number, total: number): string {
	return `${covered} of ${total} ${total === 1 ? "check" : "checks"} covered`;
}

export function profileStateText(health: EntityHealth): string {
	switch (health.profileState) {
		case "enabled":
			return `Polling, version ${health.profileVersion}`;
		case "disabled":
			return `Not polling, version ${health.profileVersion}`;
		case "retired":
			return "Retired";
		default:
			return "Not configured";
	}
}

/** A ratio as a percentage, keeping up to three decimals: 0.005 is "0.5%". */
export function formatRatio(ratio: number): string {
	return `${parseFloat((ratio * 100).toFixed(3))}%`;
}

export function formatCount(value: number | undefined): string {
	if (value === undefined) {
		return "—";
	}
	return value.toLocaleString(undefined, { maximumFractionDigits: 2 });
}

// Decimals a stored maximum error percentage shows, in the rule and in the editor alike.
const thresholdDecimals = 4;

type ThresholdPercent = {
	// The percentage as shown, without a sign: "1.2346".
	shown: string;
	// The stored percentage in full: "1.23456789".
	exact: string;
	rounded: boolean;
};

/**
 * A stored maximum error ratio as a percentage. It moves the decimal point of the ratio's text two places, so 0.011
 * is "1.1" rather than 1.0999999999999999, and rounds to the shown decimals.
 */
export function thresholdPercent(ratio: number): ThresholdPercent {
	const [mantissa, exponent = "0"] = `${ratio}`.toLowerCase().split("e");
	const percent = Number(`${mantissa}e${Number(exponent) + 2}`);
	const shownValue = parseFloat(percent.toFixed(thresholdDecimals));
	return { shown: `${shownValue}`, exact: `${percent}`, rounded: shownValue !== percent };
}

/** The rule a request error ratio check judges each bucket by. A rounded maximum says so. */
export function ruleText(config: EntityHealthCheckConfig): string {
	const objective = config.requestErrorRatio;
	if (!objective) {
		return "Unknown rule";
	}
	const floor = objective.minRequests || defaultMinRequests;
	const threshold = thresholdPercent(objective.maxErrorRatio);
	let maximum = `${threshold.shown}%`;
	if (threshold.rounded) {
		maximum = `about ${maximum}`;
	}
	return `At most ${maximum} errors in each 5-minute bucket with at least ${formatCount(floor)} requests`;
}

function matcherText(matchers: AutoWatchLabelMatcher[]): string {
	const parts: string[] = [];
	for (const matcher of matchers) {
		const op = matcher.op === "regex" ? "=~" : "=";
		parts.push(`${matcher.label}${op}"${matcher.value}"`);
	}
	return parts.join(", ");
}

type SelectorText = { requests: string; errors: string };

/** The selectors of a read, as an operator writes them. */
export function selectorText(read: WatchErrorRatioRead): SelectorText {
	const requests = `${read.requestMetric}{${matcherText(read.serviceMatchers)}}`;
	if (read.errorKind === "label_match") {
		return { requests, errors: `requests with ${matcherText(read.errorMatchers)}` };
	}
	return { requests, errors: read.errorMetric };
}

const bucketResultLabels: Record<EntityHealthBucket["result"], string> = {
	pass: "Pass",
	breach: "Breach",
	gap: "Gap",
};

export function bucketResultText(bucket: EntityHealthBucket): string {
	const label = bucketResultLabels[bucket.result];
	if (bucket.reason) {
		return `${label}: ${healthReasonText(bucket.reason)}`;
	}
	return label;
}

export function bucketRatioText(bucket: EntityHealthBucket): string {
	if (bucket.requests === undefined || bucket.errors === undefined || bucket.requests === 0) {
		return "—";
	}
	return formatRatio(bucket.errors / bucket.requests);
}

function dayKey(date: Date, timeZone: string): string {
	return new Intl.DateTimeFormat("en-GB", {
		timeZone,
		year: "numeric",
		month: "2-digit",
		day: "2-digit",
	}).format(date);
}

// A time of day, with the day when it is not today and the year when it is not this year.
function bucketTimeText(date: Date, settings: TimeDisplaySettings, now: Date, withDay: boolean): string {
	const options: Intl.DateTimeFormatOptions = {
		timeZone: settings.timeZone,
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: settings.hourCycle ?? "h23",
	};
	if (withDay) {
		options.day = "numeric";
		options.month = "short";
		const yearOptions: Intl.DateTimeFormatOptions = { timeZone: settings.timeZone, year: "numeric" };
		const year = new Intl.DateTimeFormat("en-GB", yearOptions);
		if (year.format(date) !== year.format(now)) {
			options.year = "numeric";
		}
	}
	return new Intl.DateTimeFormat("en-GB", options).format(date);
}

/**
 * A bucket's time range, always with its times: "10:00–10:05" today, "15 Dec, 10:00–10:05" on another day, and the
 * end's day too when the range crosses midnight.
 */
export function bucketRangeText(
	start: string,
	end: string,
	settings: TimeDisplaySettings = timeDisplay.settings,
	now = Date.now()
): string {
	const startDate = new Date(start);
	const endDate = new Date(end);
	const nowDate = new Date(now);
	const startDay = dayKey(startDate, settings.timeZone);
	const startToday = startDay === dayKey(nowDate, settings.timeZone);
	const sameDay = startDay === dayKey(endDate, settings.timeZone);
	const startText = bucketTimeText(startDate, settings, nowDate, !startToday);
	if (sameDay) {
		return `${startText}–${bucketTimeText(endDate, settings, nowDate, false)}`;
	}
	return `${startText} – ${bucketTimeText(endDate, settings, nowDate, true)}`;
}

/** The short name of the display time zone at a time, such as "GMT+8", which bucket ranges leave out. */
export function bucketZoneText(at: string, settings: TimeDisplaySettings = timeDisplay.settings): string {
	const parts = new Intl.DateTimeFormat("en-GB", {
		timeZone: settings.timeZone,
		timeZoneName: "short",
	}).formatToParts(new Date(at));
	return parts.find((part) => part.type === "timeZoneName")?.value ?? settings.timeZone;
}

export type LatestEvidenceStanding = "counts" | "expired" | "not_counted";

/**
 * How a check's latest recorded assessment stands now: counting toward coverage until it expires, expired, or
 * fresh but not counted, because it was insufficient or the check cannot be judged now (an invalid binding or an
 * inactive environment).
 */
export function latestEvidenceStanding(
	validUntil: string,
	asOf: string,
	covered: boolean
): LatestEvidenceStanding {
	if (isExpired(validUntil, asOf)) {
		return "expired";
	}
	if (covered) {
		return "counts";
	}
	return "not_counted";
}

/** Whether recorded evidence no longer counts at the time the health was derived. */
export function isExpired(validUntil: string, asOf: string): boolean {
	return new Date(asOf).getTime() >= new Date(validUntil).getTime();
}

/** The volume a verified preview matched in the last hour; the error rate only when there were requests. */
export function previewVolumeText(verification: AutoWatchVerification): string {
	const volume = `${verification.seriesCount} series, ${formatCount(verification.requests)} requests`;
	if (verification.errorRate === undefined) {
		return volume;
	}
	return `${volume}, ${formatRatio(verification.errorRate)} errors`;
}

/** Why a preview did not verify. */
export function previewFailureText(verification: AutoWatchVerification): string {
	const detail = verification.failureDetail ?? "";
	switch (verification.failure) {
		case "no_request_series":
			return "The request selectors matched no series. A check needs matching request series; series with no recent traffic are accepted with a warning.";
		case "error_label_absent":
			return `No matched request series carries all the error labels: ${detail}.`;
		case "unknown_error_metric":
			return `The installation has no series of the error counter "${detail}".`;
		case "invalid_samples":
			return "The installation returned a negative or non-finite count.";
		case "read_failed":
			return `The preview read failed: ${healthReasonText(detail).toLowerCase()}.`;
		default:
			return "The read did not verify.";
	}
}

const previewWarningTexts: Record<string, string> = {
	zero_traffic: "The matched series had no requests recently. Buckets are gaps until requests arrive.",
};

export function previewWarningText(warning: string): string {
	return previewWarningTexts[warning] ?? warning;
}

/** The labels of the sampled series, in a stable column order. */
export function sampleLabels(sample: Record<string, string>[]): string[] {
	const labels = new Set<string>();
	for (const series of sample) {
		for (const label of Object.keys(series)) {
			labels.add(label);
		}
	}
	return [...labels].sort();
}

type CostEstimate = {
	checks: number;
	readsPerDay: number;
	maxQueriesPerDay: number;
};

/** What polling the drafted checks costs, from the server's per-check figures. */
export function costEstimate(cost: EntityHealthCost, checks: number): CostEstimate {
	const readsPerDay = checks * cost.readsPerCheckPerDay;
	return { checks, readsPerDay, maxQueriesPerDay: readsPerDay * cost.queriesPerRead };
}

export type HealthCheckDraft = {
	// Identifies the draft in the editor; an existing check's ID, or a local one for a new check.
	key: string;
	id?: string;
	name: string;
	responsibility: string;
	segmentId: string;
	integrationId: string;
	requestMetric: string;
	serviceMatchers: MatcherDraft[];
	errorKind: WatchErrorRatioRead["errorKind"];
	errorMatchers: MatcherDraft[];
	errorMetric: string;
	// The rule as typed: a percentage, and a request floor where blank takes the default.
	maxErrorPercent: string;
	minRequests: string;
	// A saved check's stored maximum ratio and the rounded percentage the form shows for it. The stored ratio is
	// saved unchanged while the field still shows that percentage.
	savedMaxErrorRatio?: number;
	savedMaxErrorPercent?: string;
};

export function emptyCheckDraft(key: string): HealthCheckDraft {
	return {
		key,
		name: "",
		responsibility: "",
		segmentId: "",
		integrationId: "",
		requestMetric: "",
		serviceMatchers: [emptyMatcher()],
		errorKind: "label_match",
		errorMatchers: [{ label: "status", op: "regex", value: "5.." }],
		errorMetric: "",
		maxErrorPercent: "1",
		minRequests: "",
	};
}

function draftMatchers(matchers: AutoWatchLabelMatcher[]): MatcherDraft[] {
	const drafts: MatcherDraft[] = [];
	for (const matcher of matchers) {
		drafts.push({ label: matcher.label, op: matcher.op, value: matcher.value });
	}
	if (drafts.length === 0) {
		drafts.push(emptyMatcher());
	}
	return drafts;
}

export function draftFromCheck(check: EntityHealthCheck): HealthCheckDraft {
	const draft = emptyCheckDraft(check.id);
	draft.id = check.id;
	draft.name = check.name;
	draft.responsibility = check.responsibility;
	draft.segmentId = check.segmentId ?? "";
	const objective = check.config.requestErrorRatio;
	if (!objective) {
		return draft;
	}
	draft.integrationId = objective.integrationId;
	draft.requestMetric = objective.read.requestMetric;
	draft.serviceMatchers = draftMatchers(objective.read.serviceMatchers);
	draft.errorKind = objective.read.errorKind;
	draft.errorMatchers = draftMatchers(objective.read.errorMatchers);
	draft.errorMetric = objective.read.errorMetric;
	draft.maxErrorPercent = thresholdPercent(objective.maxErrorRatio).shown;
	draft.savedMaxErrorRatio = objective.maxErrorRatio;
	draft.savedMaxErrorPercent = draft.maxErrorPercent;
	const minRequests = objective.minRequests ?? 0;
	if (minRequests > 0) {
		draft.minRequests = `${minRequests}`;
	}
	return draft;
}

/**
 * The stored maximum percentage in full while the draft shows it rounded and unedited, or undefined. Saving keeps
 * the stored value until the field is edited.
 */
export function roundedStoredMaximum(draft: HealthCheckDraft): string | undefined {
	if (draft.savedMaxErrorRatio === undefined || draft.maxErrorPercent !== draft.savedMaxErrorPercent) {
		return undefined;
	}
	const threshold = thresholdPercent(draft.savedMaxErrorRatio);
	if (!threshold.rounded) {
		return undefined;
	}
	return threshold.exact;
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

/** The read a draft describes. It sends only the fields its error kind uses. */
export function readFromDraft(draft: HealthCheckDraft): WatchErrorRatioRead {
	const read: WatchErrorRatioRead = {
		requestMetric: draft.requestMetric.trim(),
		serviceMatchers: matchersFromDrafts(draft.serviceMatchers),
		errorKind: draft.errorKind,
		errorMatchers: [],
		errorMetric: "",
	};
	if (draft.errorKind === "label_match") {
		read.errorMatchers = matchersFromDrafts(draft.errorMatchers);
	} else {
		read.errorMetric = draft.errorMetric.trim();
	}
	return read;
}

function sortedMatchers(matchers: AutoWatchLabelMatcher[]): string[] {
	const keys: string[] = [];
	for (const matcher of matchers) {
		keys.push(JSON.stringify([matcher.label, matcher.op, matcher.value]));
	}
	return keys.sort();
}

/**
 * Identifies what a binding selects: the installation, segment and complete read, with matchers in any order. Two
 * bindings with the same key need no new preview. The datasource is not part of it; the server checks that.
 */
export function bindingKey(integrationId: string, segmentId: string, read: WatchErrorRatioRead): string {
	const errorMatchers = read.errorKind === "label_match" ? sortedMatchers(read.errorMatchers) : [];
	const errorMetric = read.errorKind === "separate_counter" ? read.errorMetric : "";
	return JSON.stringify([
		integrationId,
		segmentId,
		read.requestMetric,
		sortedMatchers(read.serviceMatchers),
		read.errorKind,
		errorMatchers,
		errorMetric,
	]);
}

export function draftBindingKey(draft: HealthCheckDraft): string {
	return bindingKey(draft.integrationId, draft.segmentId, readFromDraft(draft));
}

export function checkBindingKey(check: EntityHealthCheck): string | undefined {
	const objective = check.config.requestErrorRatio;
	if (!objective) {
		return undefined;
	}
	return bindingKey(objective.integrationId, check.segmentId ?? "", objective.read);
}

export function previewBindingKey(preview: EntityHealthBindingPreview): string {
	return bindingKey(preview.integrationId, preview.segmentId ?? "", preview.read);
}

/**
 * How a drafted binding relates to the saved one: a new check, a changed binding, the saved binding known to be
 * invalid, or the saved valid binding.
 */
export type BindingState = "new" | "changed" | "invalid" | "unchanged";

export function bindingState(
	draft: HealthCheckDraft,
	saved: EntityHealthCheck | undefined,
	invalid: boolean
): BindingState {
	if (!saved) {
		return "new";
	}
	if (checkBindingKey(saved) !== draftBindingKey(draft)) {
		return "changed";
	}
	if (invalid) {
		return "invalid";
	}
	return "unchanged";
}

/**
 * Whether saving needs a fresh preview and scope confirmation: a new or changed binding always does, and a binding
 * known to be invalid does when the profile is to poll.
 */
export function needsConfirmation(binding: BindingState, enabled: boolean): boolean {
	if (binding === "new" || binding === "changed") {
		return true;
	}
	return binding === "invalid" && enabled;
}

type ParsedRule = { maxErrorRatio: number; minRequests: number } | { error: string };

// A decimal number, optionally with an exponent, as typed.
const decimalPattern = /^(\d+\.?\d*|\.\d+)(e[+-]?\d+)?$/i;

// A typed decimal percentage as a ratio. It moves the decimal point of the text two places and converts once, so the
// ratio is the nearest number to the value typed, with no rounding before the shift.
function percentToRatio(typed: string): number {
	const [mantissa, exponent = "0"] = typed.toLowerCase().split("e");
	return Number(`${mantissa}e${Number(exponent) - 2}`);
}

/**
 * The rule a draft describes. An untouched maximum keeps the stored ratio rather than its rounded display; an
 * edited one is the typed percentage, divided by 100 in decimal so that "1.1" is 0.011 exactly as typed.
 */
export function parseRule(draft: HealthCheckDraft): ParsedRule {
	const typed = draft.maxErrorPercent.trim();
	const percent = Number(typed);
	if (!decimalPattern.test(typed) || !Number.isFinite(percent) || percent < 0 || percent > 100) {
		return { error: "The maximum error rate is a percentage from 0 to 100." };
	}
	let maxErrorRatio = percentToRatio(typed);
	if (draft.savedMaxErrorRatio !== undefined && draft.maxErrorPercent === draft.savedMaxErrorPercent) {
		maxErrorRatio = draft.savedMaxErrorRatio;
	}
	let minRequests = 0;
	if (draft.minRequests.trim() !== "") {
		minRequests = Number(draft.minRequests.trim());
		if (!Number.isFinite(minRequests) || minRequests <= 0) {
			return { error: "The minimum requests per bucket is a positive number, or blank for 100." };
		}
	}
	return { maxErrorRatio, minRequests };
}

/**
 * The check as the save sends it. A confirmed preview supplies the datasource it was checked against; otherwise
 * the check keeps the datasource it was saved with.
 */
export function saveCheckInput(
	draft: HealthCheckDraft,
	rule: { maxErrorRatio: number; minRequests: number },
	saved: EntityHealthCheck | undefined,
	confirmedPreview: EntityHealthBindingPreview | undefined
): SaveEntityHealthCheckInput {
	let datasource = saved?.config.requestErrorRatio?.datasource ?? "";
	if (confirmedPreview) {
		datasource = confirmedPreview.datasource;
	}
	const input: SaveEntityHealthCheckInput = {
		name: draft.name.trim(),
		responsibility: draft.responsibility.trim(),
		config: {
			kind: "request_error_ratio",
			requestErrorRatio: {
				integrationId: draft.integrationId,
				datasource,
				read: readFromDraft(draft),
				maxErrorRatio: rule.maxErrorRatio,
				minRequests: rule.minRequests,
			},
		},
		scopeConfirmed: confirmedPreview !== undefined,
	};
	if (draft.id) {
		input.id = draft.id;
	}
	if (draft.segmentId) {
		input.segmentId = draft.segmentId;
	}
	return input;
}

/**
 * Whether saving the drafts would change nothing the server stores: the same enablement, and each saved check kept
 * with its name, responsibility, binding, maximum and minimum unchanged. The maximum is compared as the ratio the
 * draft would save, not as its rounded display. A draft to be confirmed again counts as a change, since the save
 * verifies its binding anew.
 */
export function draftsMatchProfile(
	profile: EntityHealthProfile | undefined,
	enabled: boolean,
	drafts: HealthCheckDraft[],
	reconfirmed: (draft: HealthCheckDraft) => boolean
): boolean {
	if (!profile || profile.enabled !== enabled || profile.checks.length !== drafts.length) {
		return false;
	}
	const saved = new Map<string, EntityHealthCheck>();
	for (const check of profile.checks) {
		saved.set(check.id, check);
	}
	for (const draft of drafts) {
		const check = draft.id ? saved.get(draft.id) : undefined;
		if (!check || !draftMatchesCheck(draft, check) || reconfirmed(draft)) {
			return false;
		}
	}
	return true;
}

function draftMatchesCheck(draft: HealthCheckDraft, check: EntityHealthCheck): boolean {
	const objective = check.config.requestErrorRatio;
	if (!objective) {
		return false;
	}
	if (draft.name.trim() !== check.name || draft.responsibility.trim() !== check.responsibility) {
		return false;
	}
	if (checkBindingKey(check) !== draftBindingKey(draft)) {
		return false;
	}
	const rule = parseRule(draft);
	if ("error" in rule) {
		return false;
	}
	// A blank or zero minimum is saved as the default, so either matches a stored default.
	const minRequests = rule.minRequests || defaultMinRequests;
	const storedMinRequests = objective.minRequests || defaultMinRequests;
	return rule.maxErrorRatio === objective.maxErrorRatio && minRequests === storedMinRequests;
}

/** Why the profile cannot poll with the given number of checks, or none. */
export function enablementBlockers(eligibility: EntityHealthEligibility, checks: number): string[] {
	const blockers: string[] = [];
	if (eligibility.environmentArchived) {
		blockers.push("The environment is archived.");
	} else if (eligibility.environmentWatchMode !== "watched") {
		blockers.push("Health checks poll only in a watched environment.");
	}
	const limit = pollingLimitBlocker(eligibility, checks);
	if (limit) {
		blockers.push(limit);
	}
	return blockers;
}

/** Why the organization's limit on polled checks refuses the drafted checks, or undefined within it. */
export function pollingLimitBlocker(
	eligibility: EntityHealthEligibility,
	checks: number
): string | undefined {
	const other = eligibility.otherEnabledChecks;
	const available = Math.max(0, eligibility.maxEnabledChecks - other);
	if (checks <= available) {
		return undefined;
	}
	if (available === 0) {
		return `No more checks can poll: the organization already polls ${other} of at most ${eligibility.maxEnabledChecks}.`;
	}
	const drafted = `${checks} ${checks === 1 ? "check" : "checks"} drafted`;
	const excess = checks - available;
	let room = `only ${available} can poll`;
	if (other > 0) {
		room = `${room}, as ${other} already ${other === 1 ? "polls" : "poll"} elsewhere`;
	}
	return `${drafted}; ${room}. Remove ${excess}.`;
}

/**
 * Whether saving interrupts current health: every save of a polling profile, or one that starts polling, starts a
 * new version and resets every check's current evidence.
 */
export function saveInterruptsHealth(view: EntityHealthProfileView, enabled: boolean): boolean {
	return enabled || view.profile?.enabled === true;
}

type InterruptionCopy = { title: string; confirmLabel: string };

/**
 * The confirmation of a save that interrupts current health. Stopping polling takes precedence, then resetting
 * current evidence, then saving a new version of a polling profile, then starting to poll.
 */
export function interruptionCopy(
	enabled: boolean,
	wasEnabled: boolean,
	resetsCurrentHealth: boolean,
	nextVersion: number
): InterruptionCopy {
	if (!enabled) {
		return { title: "Stop polling?", confirmLabel: "Stop polling" };
	}
	if (resetsCurrentHealth) {
		return { title: "Reset current health?", confirmLabel: "Save and reset" };
	}
	if (wasEnabled) {
		return { title: `Save version ${nextVersion}?`, confirmLabel: "Save" };
	}
	return { title: "Start polling?", confirmLabel: "Save" };
}
