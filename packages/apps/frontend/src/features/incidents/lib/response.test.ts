import { describe, expect, it } from "bun:test";

import type { IncidentMilestone } from "$lib/api";

import { latestResolution, responseActions } from "./response";

describe("responseActions", () => {
	it("offers mitigating or resolving a started incident", () => {
		expect(responseActions("started", true)).toEqual(["mitigated", "resolve"]);
	});

	it("offers a failed mitigation or resolving a mitigated incident", () => {
		expect(responseActions("mitigated", true)).toEqual(["mitigationFailed", "resolve"]);
	});

	it("offers reopening once resolved", () => {
		expect(responseActions("resolved", true)).toEqual(["reopen"]);
	});

	it("offers nothing while incident management is off", () => {
		expect(responseActions("started", false)).toEqual([]);
		expect(responseActions("mitigated", false)).toEqual([]);
		expect(responseActions("resolved", false)).toEqual([]);
	});
});

describe("reopening", () => {
	const milestone = (id: string, kind: IncidentMilestone["attributes"]["kind"], timestamp: string) =>
		({ id, attributes: { kind, timestamp } }) as IncidentMilestone;

	it("reopens from the latest resolution", () => {
		const resolvedAt = latestResolution([
			milestone("b", "resolution", "2026-11-27T10:00:00Z"),
			milestone("c", "impact", "2026-11-27T11:00:00Z"),
			milestone("d", "resolution", "2026-11-27T12:00:00Z"),
			milestone("a", "impact", "2026-11-27T09:00:00Z"),
		]);
		expect(resolvedAt).toBe("2026-11-27T12:00:00Z");
		expect(latestResolution([milestone("a", "impact", "2026-11-27T09:00:00Z")])).toBeUndefined();
	});
});
