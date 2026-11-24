import { describe, expect, test } from "bun:test";

import type { AlertServiceMatches } from "$lib/api";

import { serviceMatchesView } from "./alertmanagerServiceMatches";

const matches = (overrides: Partial<AlertServiceMatches> = {}): AlertServiceMatches => ({
	since: "2026-11-19T10:00:00Z",
	alerts: 5,
	withService: 3,
	unmatchedLabels: [
		{ name: "pod", alerts: 2 },
		{ name: "namespace", alerts: 1 },
	],
	...overrides,
});

describe("alertmanager recent alerts", () => {
	test("counts the alerts that named a service and lists the labels on the others, in order", () => {
		const view = serviceMatchesView(matches());
		if (view.kind !== "alerts") {
			throw new Error(`expected alerts, got ${view.kind}`);
		}
		expect(view.message).toContain("3 of 5");
		expect(view.unmatchedLabels.map((label) => label.name)).toEqual(["pod", "namespace"]);
	});

	test("no alerts is not a count of zero matches", () => {
		const view = serviceMatchesView(matches({ alerts: 0, withService: 0, unmatchedLabels: [] }));
		expect(view.kind).toBe("none");
	});
});
