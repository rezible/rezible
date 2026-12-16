import { describe, expect, test } from "bun:test";
import type {
	EntityHealth,
	EntityHealthBindingPreview,
	EntityHealthCheck,
	EntityHealthCheckStatus,
	EntityHealthEligibility,
} from "$lib/api";
import {
	bucketRangeText,
	bucketZoneText,
	draftsMatchProfile,
	healthSummaryReasons,
	interruptionCopy,
	ruleText,
	thresholdPercent,
	draftFromCheck,
	enablementBlockers,
	isExpired,
	bindingState,
	latestEvidenceStanding,
	needsConfirmation,
	previewVolumeText,
	parseRule,
	previewBindingKey,
	draftBindingKey,
	saveCheckInput,
	type HealthCheckDraft,
} from "./health";

function savedCheck(): EntityHealthCheck {
	return {
		id: "check",
		name: "Checkout errors",
		responsibility: "",
		config: {
			kind: "request_error_ratio",
			requestErrorRatio: {
				integrationId: "metrics",
				datasource: "prometheus-a",
				maxErrorRatio: 0.01,
				minRequests: 0,
				read: {
					requestMetric: "http_requests_total",
					serviceMatchers: [
						{ label: "service", op: "eq", value: "checkout" },
						{ label: "env", op: "eq", value: "production" },
					],
					errorKind: "label_match",
					errorMatchers: [{ label: "status", op: "regex", value: "5.." }],
					errorMetric: "",
				},
			},
		},
	};
}

function preview(datasource: string, check: EntityHealthCheck): EntityHealthBindingPreview {
	const objective = check.config.requestErrorRatio!;
	return {
		entityId: "entity",
		environmentId: "production",
		integrationId: objective.integrationId,
		datasource,
		read: objective.read,
		verification: {
			checkedAt: "2026-12-16T10:00:00Z",
			verified: true,
			seriesCount: 1,
			requests: 1000,
			errors: 5,
		},
		seriesSample: [],
		warnings: [],
	};
}

describe("bindingState", () => {
	test("a new check needs a preview and confirmation", () => {
		const draft = draftFromCheck(savedCheck());
		draft.id = undefined;
		expect(bindingState(draft, undefined, false)).toBe("new");
		expect(needsConfirmation("new", false)).toBe(true);
	});

	test("reordered matchers and a threshold edit keep the confirmed binding", () => {
		const check = savedCheck();
		const draft = draftFromCheck(check);
		draft.serviceMatchers.reverse();
		draft.maxErrorPercent = "0.5";
		draft.minRequests = "200";
		expect(bindingState(draft, check, false)).toBe("unchanged");
		expect(needsConfirmation("unchanged", true)).toBe(false);
	});

	test("a changed selector, segment or error definition needs confirmation again", () => {
		const check = savedCheck();

		const matcher = draftFromCheck(check);
		matcher.serviceMatchers[0].value = "payments";
		expect(bindingState(matcher, check, false)).toBe("changed");

		const segment = draftFromCheck(check);
		segment.segmentId = "eu-west";
		expect(bindingState(segment, check, true)).toBe("changed");

		const errors = draftFromCheck(check);
		errors.errorKind = "separate_counter";
		errors.errorMetric = "http_errors_total";
		expect(bindingState(errors, check, false)).toBe("changed");

		expect(needsConfirmation("changed", false)).toBe(true);
	});

	test("an unchanged invalid binding needs confirmation only to poll", () => {
		const check = savedCheck();
		expect(bindingState(draftFromCheck(check), check, true)).toBe("invalid");
		expect(needsConfirmation("invalid", true)).toBe(true);
		expect(needsConfirmation("invalid", false)).toBe(false);
	});
});

describe("previewVolumeText", () => {
	const zeroTraffic = {
		checkedAt: "2026-12-16T10:00:00Z",
		verified: true,
		seriesCount: 2,
		requests: 0,
		errors: 0,
	};

	test("a zero-traffic preview states its volume without an error rate", () => {
		expect(previewVolumeText(zeroTraffic)).toBe("2 series, 0 requests");
	});
});

test("a preview matches the draft it was taken of until the binding changes", () => {
	const check = savedCheck();
	const draft = draftFromCheck(check);
	const taken = preview("prometheus-a", check);
	expect(previewBindingKey(taken)).toBe(draftBindingKey(draft));

	draft.requestMetric = "grpc_requests_total";
	expect(previewBindingKey(taken)).not.toBe(draftBindingKey(draft));
});

describe("saveCheckInput", () => {
	test("a confirmed preview supplies its datasource and confirms the scope", () => {
		const check = savedCheck();
		const draft = draftFromCheck(check);
		const input = saveCheckInput(
			draft,
			{ maxErrorRatio: 0.01, minRequests: 0 },
			check,
			preview("prometheus-b", check)
		);
		expect(input.config.requestErrorRatio?.datasource).toBe("prometheus-b");
		expect(input.scopeConfirmed).toBe(true);
		expect(input.id).toBe("check");
	});

	test("an unchanged binding keeps its saved datasource without confirming", () => {
		const check = savedCheck();
		const draft = draftFromCheck(check);
		const input = saveCheckInput(draft, { maxErrorRatio: 0.005, minRequests: 0 }, check, undefined);
		expect(input.config.requestErrorRatio?.datasource).toBe("prometheus-a");
		expect(input.config.requestErrorRatio?.maxErrorRatio).toBe(0.005);
		expect(input.scopeConfirmed).toBe(false);
		expect(input.segmentId).toBeUndefined();
	});
});

describe("parseRule", () => {
	test("reads the maximum as a percentage and a blank floor as the default", () => {
		const draft = draftFromCheck(savedCheck());
		draft.maxErrorPercent = "0.5";
		draft.minRequests = "";
		expect(parseRule(draft)).toEqual({ maxErrorRatio: 0.005, minRequests: 0 });
	});

	test("keeps a precise stored maximum through an unrelated edit", () => {
		for (const maxErrorRatio of [0.012345, 0.0123456, 0.0000001]) {
			const check = savedCheck();
			check.config.requestErrorRatio!.maxErrorRatio = maxErrorRatio;
			const draft = draftFromCheck(check);
			draft.name = "Renamed";
			const rule = parseRule(draft);
			if ("error" in rule) {
				throw new Error(rule.error);
			}
			expect(
				saveCheckInput(draft, rule, check, undefined).config.requestErrorRatio?.maxErrorRatio
			).toBe(maxErrorRatio);
		}
	});

	test("saves an edited maximum as typed", () => {
		const check = savedCheck();
		check.config.requestErrorRatio!.maxErrorRatio = 0.0123456;
		const draft = draftFromCheck(check);
		for (const [typed, maxErrorRatio] of [
			["1.1", 0.011],
			["1.2347", 0.012347],
			["0.0007", 0.000007],
			["1.0000000000000003", 0.010000000000000004],
			["5e-5", 0.0000005],
		] as const) {
			draft.maxErrorPercent = typed;
			expect(parseRule(draft)).toEqual({ maxErrorRatio, minRequests: 0 });
		}
	});

	test("refuses a maximum outside 0 to 100 and a floor that is not positive", () => {
		const draft = draftFromCheck(savedCheck());
		draft.maxErrorPercent = "101";
		expect("error" in parseRule(draft)).toBe(true);

		draft.maxErrorPercent = "1";
		draft.minRequests = "0";
		expect("error" in parseRule(draft)).toBe(true);
	});
});

describe("enablementBlockers", () => {
	const eligible: EntityHealthEligibility = {
		environmentWatchMode: "watched",
		environmentArchived: false,
		invalidBindings: [],
		otherEnabledChecks: 3,
		maxEnabledChecks: 5,
	};

	test("allows polling up to the organization's limit", () => {
		expect(enablementBlockers(eligible, 2)).toEqual([]);
		expect(enablementBlockers(eligible, 3)).toHaveLength(1);
	});

	test("over the limit, says how many drafted checks to remove", () => {
		const unused = { ...eligible, otherEnabledChecks: 0 };
		expect(enablementBlockers(unused, 6)[0]).toContain("Remove 1");
		expect(enablementBlockers(eligible, 4)[0]).toContain("Remove 2");
	});

	test("refuses a passive or archived environment", () => {
		expect(enablementBlockers({ ...eligible, environmentWatchMode: "passive" }, 1)).toHaveLength(1);
		expect(enablementBlockers({ ...eligible, environmentArchived: true }, 1)).toHaveLength(1);
	});
});

test("evidence expires at its valid-until time", () => {
	expect(isExpired("2026-12-16T11:00:00Z", "2026-12-16T10:59:59Z")).toBe(false);
	expect(isExpired("2026-12-16T11:00:00Z", "2026-12-16T11:00:00Z")).toBe(true);
});

test("fresh evidence that does not count toward coverage is not said to count", () => {
	const validUntil = "2026-12-16T11:00:00Z";
	const asOf = "2026-12-16T10:50:00Z";
	expect(latestEvidenceStanding(validUntil, asOf, true)).toBe("counts");
	expect(latestEvidenceStanding(validUntil, asOf, false)).toBe("not_counted");
	expect(latestEvidenceStanding(validUntil, validUntil, false)).toBe("expired");
});

describe("bucketRangeText", () => {
	const utc = { timeZone: "UTC" };
	const now = Date.parse("2026-12-16T12:00:00Z");

	test("shows the times of a bucket today", () => {
		expect(bucketRangeText("2026-12-16T10:00:00Z", "2026-12-16T10:05:00Z", utc, now)).toBe("10:00–10:05");
	});

	test("shows the day and times of an earlier bucket", () => {
		const text = bucketRangeText("2026-12-15T10:00:00Z", "2026-12-15T10:05:00Z", utc, now);
		expect(text).toBe("15 Dec, 10:00–10:05");
	});

	test("shows both days of a bucket crossing midnight", () => {
		const text = bucketRangeText("2026-12-14T23:55:00Z", "2026-12-15T00:00:00Z", utc, now);
		expect(text).toBe("14 Dec, 23:55 – 15 Dec, 00:00");
	});
});

function checkStatus(
	name: string,
	verdict: EntityHealth["verdict"],
	reasons: string[]
): EntityHealthCheckStatus {
	const check = savedCheck();
	check.id = name;
	check.name = name;
	return { check, verdict, reasons, covered: verdict !== "unknown" };
}

function entityHealth(checks: EntityHealthCheckStatus[], reasons: string[]): EntityHealth {
	return {
		asOf: "2026-12-16T12:00:00Z",
		checks,
		covered: 0,
		entityId: "entity",
		environmentId: "production",
		profileState: "enabled",
		profileVersion: 1,
		reasons,
		total: checks.length,
		verdict: "unhealthy",
	};
}

describe("healthSummaryReasons", () => {
	test("names the breaching check before another check's reasons", () => {
		const health = entityHealth(
			[
				checkStatus("Search", "unknown", ["insufficient_traffic"]),
				checkStatus("Checkout", "unhealthy", []),
			],
			["insufficient_traffic"]
		);
		const reasons = healthSummaryReasons(health);
		expect(reasons).toHaveLength(2);
		expect(reasons[0]).toStartWith("Checkout: ");
		expect(reasons[1]).toBe("Search: Too few requests to judge");
	});

	test("states a reason of the whole profile once, without a check's name", () => {
		const health = entityHealth(
			[
				checkStatus("Search", "unknown", ["profile_disabled"]),
				checkStatus("Checkout", "unknown", ["profile_disabled"]),
			],
			["profile_disabled"]
		);
		expect(healthSummaryReasons(health)).toEqual(["Polling is disabled"]);
	});
});

describe("interruptionCopy", () => {
	test("stopping polling takes precedence over resetting current health", () => {
		expect(interruptionCopy(false, true, true, 3)).toEqual({
			title: "Stop polling?",
			confirmLabel: "Stop polling",
		});
		const titles = new Set([
			interruptionCopy(true, true, true, 3).title,
			interruptionCopy(true, true, false, 3).title,
			interruptionCopy(true, false, false, 1).title,
		]);
		expect(titles.size).toBe(3);
		expect(titles.has("Stop polling?")).toBe(false);
	});
});

describe("thresholdPercent", () => {
	test("the rule and the editor show the same rounded maximum, and the rule says it is rounded", () => {
		const check = savedCheck();
		check.config.requestErrorRatio!.maxErrorRatio = 0.0123456789;
		const threshold = thresholdPercent(0.0123456789);
		expect(threshold).toEqual({ shown: "1.2346", exact: "1.23456789", rounded: true });
		expect(draftFromCheck(check).maxErrorPercent).toBe(threshold.shown);
		expect(ruleText(check.config)).toContain("about 1.2346%");
	});

	test("a maximum shown in full is not marked rounded", () => {
		expect(thresholdPercent(0.011)).toEqual({ shown: "1.1", exact: "1.1", rounded: false });
		expect(ruleText(savedCheck().config)).toContain("At most 1% errors");
	});
});

test("bucket ranges name their zone once", () => {
	expect(bucketZoneText("2026-12-16T10:00:00Z", { timeZone: "UTC" })).toBe("UTC");
	expect(bucketZoneText("2026-12-16T10:00:00Z", { timeZone: "Australia/Perth" })).toBe("GMT+8");
});

describe("draftsMatchProfile", () => {
	function profile(enabled: boolean) {
		const check = savedCheck();
		check.config.requestErrorRatio!.maxErrorRatio = 0.0123456789;
		return { id: "profile", version: 4, enabled, checks: [check] };
	}
	const neverReconfirmed = () => false;

	test("an untouched draft matches, though its maximum shows rounded", () => {
		const saved = profile(true);
		const drafts = [draftFromCheck(saved.checks[0])];
		expect(draftsMatchProfile(saved, true, drafts, neverReconfirmed)).toBe(true);
	});

	test("any stored change does not match", () => {
		const saved = profile(true);
		expect(draftsMatchProfile(saved, false, [draftFromCheck(saved.checks[0])], neverReconfirmed)).toBe(
			false
		);
		expect(
			draftsMatchProfile(undefined, false, [draftFromCheck(saved.checks[0])], neverReconfirmed)
		).toBe(false);

		const edits: ((draft: HealthCheckDraft) => void)[] = [
			(draft) => (draft.name = "Renamed"),
			(draft) => (draft.responsibility = "Takes payments"),
			(draft) => (draft.maxErrorPercent = "1.5"),
			(draft) => (draft.minRequests = "200"),
			(draft) => (draft.segmentId = "canary"),
			(draft) => (draft.requestMetric = "other_total"),
		];
		for (const edit of edits) {
			const draft = draftFromCheck(saved.checks[0]);
			edit(draft);
			expect(draftsMatchProfile(saved, true, [draft], neverReconfirmed)).toBe(false);
		}

		const added = [draftFromCheck(saved.checks[0]), draftFromCheck(savedCheck())];
		expect(draftsMatchProfile(saved, true, added, neverReconfirmed)).toBe(false);
	});

	test("a blank minimum matches a stored default minimum, which the save would keep", () => {
		const saved = profile(true);
		saved.checks[0].config.requestErrorRatio!.minRequests = 100;
		const blank = draftFromCheck(saved.checks[0]);
		blank.minRequests = "";
		expect(draftsMatchProfile(saved, true, [blank], neverReconfirmed)).toBe(true);

		saved.checks[0].config.requestErrorRatio!.minRequests = 0;
		const explicit = draftFromCheck(saved.checks[0]);
		explicit.minRequests = "100";
		expect(draftsMatchProfile(saved, true, [explicit], neverReconfirmed)).toBe(true);
	});

	test("a binding to verify again is a change", () => {
		const saved = profile(true);
		expect(draftsMatchProfile(saved, true, [draftFromCheck(saved.checks[0])], () => true)).toBe(false);
	});
});
