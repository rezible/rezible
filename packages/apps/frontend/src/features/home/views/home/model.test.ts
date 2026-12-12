import { expect, mock, test } from "bun:test";
import type { InboxItem } from "$lib/api";

// SvelteKit's $app modules are unavailable under bun; resolve route IDs literally.
mock.module("$app/paths", () => ({
	resolve: (route: string, params: Record<string, string | undefined> = {}) =>
		route
			.replace(/\/\[\[(\w+)(=\w+)?\]\]/g, (_, name) => (params[name] ? `/${params[name]}` : ""))
			.replace(/\[(\w+)(=\w+)?\]/g, (_, name) => params[name] ?? ""),
}));

const { inboxRow } = await import("./model");

const inboxItem = (attributes: Partial<InboxItem["attributes"]>): InboxItem => ({
	id: "item",
	attributes: { kind: "catalogue_match", occurredAt: "2026-05-14T10:00:00Z", ...attributes },
});

test("each inbox item links to where its decision is made", () => {
	const href = (attributes: Partial<InboxItem["attributes"]>) => inboxRow(inboxItem(attributes))?.href;

	expect(
		href({
			kind: "incident_role",
			incidentRole: { incidentReference: "INC-4", incidentTitle: "Outage", roleNames: ["Commander"] },
		})
	).toBe("/incidents/INC-4");
	expect(
		href({
			kind: "review",
			review: { incidentReference: "INC-4", incidentTitle: "Outage", requesterName: "Sam" },
		})
	).toBe("/incidents/INC-4/report");
	expect(
		href({ kind: "catalogue_match", catalogueMatch: { kind: "service", valueA: "a", valueB: "b" } })
	).toBe("/system/catalogue?proposal=item");
	expect(
		href({
			kind: "learning_conflict",
			learningConflict: {
				learningId: "learning",
				learningBody: "Cache is warmed.",
				openContradictions: 1,
			},
		})
	).toBe("/learnings/learning");
});

test("an incident role row names every role the member holds", () => {
	const row = inboxRow(
		inboxItem({
			kind: "incident_role",
			incidentRole: {
				incidentReference: "INC-4",
				incidentTitle: "Outage",
				roleNames: ["Commander", "Comms", "Scribe"],
			},
		})
	);
	for (const role of ["Commander", "Comms", "Scribe"]) {
		expect(row?.reason).toContain(role);
	}
});
