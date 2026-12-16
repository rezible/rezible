import { expect, test } from "bun:test";
import type { IncidentChange } from "$lib/api";
import { incidentChangeRows } from "./changes";

test("a fix linked to a proposal is planned, one linked to a runtime change applied", () => {
	const proposalFix = {
		id: "planned",
		attributes: {
			role: "fix",
			planned: true,
			note: "",
			createdAt: "",
			proposal: { id: "p", attributes: { number: 7, title: "Raise the timeout" } },
		},
	} as unknown as IncidentChange;
	const appliedFix = {
		id: "applied",
		attributes: {
			role: "fix",
			planned: false,
			note: "",
			createdAt: "",
			runtimeChange: {
				id: "c",
				attributes: {
					kind: "deployment",
					subjects: [{ displayName: "checkout" }],
					deployment: { revisionSha: "abcdef123" },
				},
			},
		},
	} as unknown as IncidentChange;
	const rows = incidentChangeRows([proposalFix, appliedFix]);
	expect(rows.map((row) => [row.label, row.roleLabel])).toEqual([
		["#7 Raise the timeout", "Planned fix"],
		["deployment of checkout abcdef1", "Applied fix"],
	]);
});
