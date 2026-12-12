import { describe, expect, it } from "bun:test";

import type { IncidentAttributes, IncidentMilestone } from "$lib/api";

import { isExternalResource, latestResolution, responseActions } from "./response";

describe("isExternalResource", () => {
	it("tells an observed incident from one managed in Rezible", () => {
		const managed = { title: "Checkout outage" } as IncidentAttributes;
		const observed = {
			title: "Search outage",
			ref: { provider: "provider-a", providerNamespace: "incidents", resourceRef: "incident-1" },
		} as IncidentAttributes;
		expect(isExternalResource(managed)).toBe(false);
		expect(isExternalResource(observed)).toBe(true);
	});
});

describe("responseActions", () => {
	it("offers mitigating or resolving a started incident", () => {
		expect(responseActions("started", true, true)).toEqual(["mitigated", "resolve"]);
	});

	it("offers a failed mitigation or resolving a mitigated incident", () => {
		expect(responseActions("mitigated", true, true)).toEqual(["mitigationFailed", "resolve"]);
	});

	it("offers reopening once resolved, when reopening is allowed", () => {
		expect(responseActions("resolved", true, true)).toEqual(["reopen"]);
		expect(responseActions("resolved", true, false)).toEqual([]);
	});

	it("keeps an open managed incident's response while reopening is not allowed", () => {
		expect(responseActions("started", true, false)).toEqual(["mitigated", "resolve"]);
		expect(responseActions("mitigated", true, false)).toEqual(["mitigationFailed", "resolve"]);
	});

	it("offers nothing for an incident it can't manage", () => {
		expect(responseActions("started", false, false)).toEqual([]);
		expect(responseActions("mitigated", false, false)).toEqual([]);
		expect(responseActions("resolved", false, false)).toEqual([]);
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
