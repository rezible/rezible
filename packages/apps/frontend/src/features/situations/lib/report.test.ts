import { expect, test } from "bun:test";
import type { Environment } from "$lib/api";
import { defaultReportEnvironmentId } from "./report";

function environment(id: string, isProduction: boolean): Environment {
	return {
		id,
		attributes: { displayName: id, isProduction, watchMode: "watched", aliases: [], segments: [] },
	};
}

test("a report defaults to the only production environment", () => {
	const environments = [environment("staging", false), environment("production", true)];
	expect(defaultReportEnvironmentId(environments)).toBe("production");
});

test("with several production environments or none, the reporter chooses", () => {
	expect(defaultReportEnvironmentId([environment("us", true), environment("eu", true)])).toBe("");
	expect(defaultReportEnvironmentId([environment("staging", false)])).toBe("");
});
