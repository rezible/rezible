import { describe, expect, it } from "bun:test";

import type { RetrospectiveDraftAttributes } from "$lib/api";

import { draftBlockHtml, draftRows } from "./draft";

const takeawayBlock = (learningId: string) => ({
	kind: "takeaway" as const,
	section: "lessons",
	title: "Failure pattern",
	lines: ["Checkout's pool saturates under retries."],
	citations: [{ kind: "operational_learning" as const, id: learningId }],
	learningId,
});

const draft = (overrides: Partial<RetrospectiveDraftAttributes>): RetrospectiveDraftAttributes => ({
	built: true,
	frozen: false,
	blocks: [takeawayBlock("pool"), takeawayBlock("flags")],
	confirmedTakeaways: [],
	...overrides,
});

describe("draftRows", () => {
	it("offers unconfirmed takeaways for confirmation while the review is open", () => {
		const rows = draftRows(
			draft({}),
			[{ kind: "field", field: "lessons", title: "Lessons", description: "" }],
			false
		);
		expect(rows.map((row) => row.takeaway?.state)).toEqual(["confirmable", "confirmable"]);
		expect(rows[0].sectionTitle).toBe("Lessons");
	});

	it("shows who confirmed a takeaway, even after the review closed", () => {
		const confirmed = {
			learningId: "pool",
			confirmedAt: "2026-11-27T00:00:00Z",
			confirmedBy: { id: "u1", attributes: { name: "Ada" } },
		} as RetrospectiveDraftAttributes["confirmedTakeaways"][number];
		const rows = draftRows(draft({ frozen: true, confirmedTakeaways: [confirmed] }), [], true);
		expect(rows[0].takeaway).toMatchObject({ state: "confirmed", confirmedBy: "Ada" });
		expect(rows[1].takeaway?.state).toBe("frozen");
	});
});

describe("draftBlockHtml", () => {
	it("inserts lines as text, never as markup", () => {
		const html = draftBlockHtml({
			kind: "actions",
			title: "Actions <taken>",
			lines: ["<script>x</script>"],
		});
		expect(html).not.toContain("<script>");
		expect(html).toContain("&lt;script&gt;");
	});
});
