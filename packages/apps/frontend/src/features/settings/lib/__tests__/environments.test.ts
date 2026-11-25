import { describe, expect, it } from "bun:test";

import type { EnvironmentSegment, UnresolvedEnvironmentAlias } from "$lib/api";
import { normalizeReportedValue, segmentRows, unresolvedResolution } from "../environments";

const unresolved = (value: string, sample: string): UnresolvedEnvironmentAlias => ({
	id: "unresolved",
	environmentId: null,
	value,
	sample,
	count: 1,
	lastSeenAt: "2026-11-25T00:00:00Z",
});

describe("normalizeReportedValue", () => {
	it("matches the backend's normalization", () => {
		expect(normalizeReportedValue(" Prod_US--East ")).toBe("prod-us-east");
		expect(normalizeReportedValue("---")).toBe("");
	});
});

describe("unresolvedResolution", () => {
	it("offers a default for events that reported no environment", () => {
		expect(unresolvedResolution(unresolved("", ""))).toBe("set_default");
	});

	it("offers nothing for a value with no letter or digit", () => {
		expect(unresolvedResolution(unresolved("", "---"))).toBe("none");
	});

	it("offers an alias for a value that names no environment", () => {
		expect(unresolvedResolution(unresolved("qa", "QA"))).toBe("alias");
	});
});

const segment = (id: string, displayName: string, parentId: string | null = null): EnvironmentSegment => ({
	id,
	attributes: { environmentId: "production", parentId, displayName, aliases: [] },
});

describe("segmentRows", () => {
	it("lists each segment after its parent, siblings by name", () => {
		const rows = segmentRows([
			segment("cell", "Cell 3", "us"),
			segment("us", "US"),
			segment("eu", "EU"),
			segment("cell-1", "Cell 1", "us"),
		]);
		expect(rows.map((row) => [row.segment.id, row.depth])).toEqual([
			["eu", 0],
			["us", 0],
			["cell-1", 1],
			["cell", 1],
		]);
	});
});
