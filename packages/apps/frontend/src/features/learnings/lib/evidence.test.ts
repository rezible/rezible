import { expect, mock, test } from "bun:test";
import type { OperationalLearningEvidence } from "$lib/api";

// SvelteKit's $app modules are unavailable under bun; resolve route IDs literally.
mock.module("$app/paths", () => ({
	resolve: (route: string, params: Record<string, string | undefined> = {}) =>
		route
			.replace(/\/\[\[(\w+)(=\w+)?\]\]/g, (_, name) => (params[name] ? `/${params[name]}` : ""))
			.replace(/\[(\w+)(=\w+)?\]/g, (_, name) => params[name] ?? ""),
}));

const { contradictionSourceView, learningEvidenceViews } = await import("./evidence");

const evidence = (overrides: Partial<OperationalLearningEvidence>): OperationalLearningEvidence => ({
	observationKey: "key",
	kind: "provider_read",
	referenceId: "ref-id",
	citedProviderReadIds: [],
	citedChangePointIds: [],
	...overrides,
});

test("evidence links to the situation, incident or event it names, and only those", () => {
	const views = learningEvidenceViews([
		evidence({ observationKey: "a", kind: "situation", situationReference: "SIT-4" }),
		evidence({ observationKey: "b", kind: "incident", incidentReference: "INC-2" }),
		evidence({ observationKey: "c", kind: "normalized_event", referenceId: "evt" }),
		evidence({ observationKey: "d", kind: "provider_read" }),
	]);
	expect(views.map((view) => view.href)).toEqual([
		"/situations/SIT-4",
		"/incidents/INC-2",
		"/events/evt",
		undefined,
	]);
});

test("a cited watch opens by its own ID", () => {
	const [view] = learningEvidenceViews([evidence({ kind: "watch", referenceId: "watch-1" })]);
	expect(view.watchId).toBe("watch-1");
	expect(view.href).toBe(undefined);
});

test("a contradiction found from a situation links to it", () => {
	const base = { id: "c1", rationale: "r", evidenceIds: [], createdAt: "2026-05-01T00:00:00Z" };
	expect(contradictionSourceView({ ...base, sourceKind: "situation", sourceId: "sit" }).href).toBe(
		"/situations/sit"
	);
	expect(
		contradictionSourceView({ ...base, sourceKind: "outcome_verification", sourceId: "ov" }).href
	).toBe(undefined);
});
