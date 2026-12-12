import { expect, test } from "bun:test";
import type { AutoWatchDefinition } from "$lib/api";
import { checkFromForm, emptyWatchForm, watchStatus } from "./watches";

function definition(attributes: Partial<AutoWatchDefinition["attributes"]>): AutoWatchDefinition {
	const base: AutoWatchDefinition["attributes"] = {
		title: "Checkout error rate",
		reasoning: "",
		scope: { environmentId: "production", entityId: "service" },
		mode: "shadow",
		check: {
			kind: "provider_read",
			providerRead: {
				integrationId: "metrics",
				read: "error_ratio",
				errorRatio: {
					requestMetric: "http_requests_total",
					serviceMatchers: [{ label: "service", op: "eq", value: "checkout" }],
					errorKind: "label_match",
					errorMatchers: [{ label: "status", op: "regex", value: "5.." }],
					errorMetric: "",
				},
			},
		},
		readEligibility: "not_verified",
	};
	return { id: "watch", attributes: { ...base, ...attributes } };
}

const passed = { checkedAt: "2026-11-25T00:00:00Z", verified: true, seriesCount: 2, requests: 10, errors: 0 };
const failed = { ...passed, verified: false, failure: "no_request_series" as const };

test("watchStatus precedence", () => {
	const cases = [
		[
			{ disabledAt: "2026-11-25T01:00:00Z", verifiedAt: "2026-11-25T00:00:00Z", verification: passed },
			"disabled",
		],
		[
			{ verifiedAt: "2026-11-25T00:00:00Z", verification: passed, readEligibility: "eligible" },
			"verified",
		],
		[
			{ verifiedAt: "2026-11-25T00:00:00Z", verification: passed, readEligibility: "stale_datasource" },
			"needs_attention",
		],
		[{ verification: failed }, "failed"],
		[{}, "unverified"],
	] as const;
	for (const [attributes, status] of cases) {
		expect(watchStatus(definition(attributes)).status).toBe(status);
	}
});

test("checkFromForm drops blank rows and fields the error ratio does not use", () => {
	const form = emptyWatchForm();
	form.requestMetric = " http_requests_total ";
	form.serviceMatchers = [
		{ label: "service", op: "eq", value: "checkout" },
		{ label: "", op: "eq", value: "" },
	];
	form.errorKind = "separate_counter";
	form.errorMetric = "http_errors_total";

	const errorRatio = checkFromForm(form).providerRead?.errorRatio;
	expect(errorRatio?.requestMetric).toBe("http_requests_total");
	expect(errorRatio?.serviceMatchers).toEqual([{ label: "service", op: "eq", value: "checkout" }]);
	expect(errorRatio?.errorMatchers).toEqual([]);
	expect(errorRatio?.errorMetric).toBe("http_errors_total");
});
