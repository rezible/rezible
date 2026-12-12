import { expect, test } from "bun:test";
import type { OperationalLearning } from "$lib/api";
import { contentFromForm, emptyLearningForm, learningFormFromLearning } from "./form";

const subject = { kind: "entity" as const, id: "checkout" };

test("a replacement keeps the superseded learning's scope, and its playbook only as a procedure", () => {
	const superseded: OperationalLearning = {
		id: "old",
		attributes: {
			kind: "procedure",
			origin: "human",
			body: "Drain the queue first.",
			status: "active",
			environment: { id: "prod" },
			playbook: { id: "playbook", title: "Drain" },
			lastVerifiedAt: "2026-05-01T00:00:00Z",
			corroborationCount: 0,
			subjects: [{ knowledgeRelationshipId: "rel", label: "checkout depends_on orders" }],
			evidence: [],
			openContradictions: [],
			createdAt: "2026-05-01T00:00:00Z",
		},
	};
	const form = learningFormFromLearning(superseded);
	const content = contentFromForm(form, subject, superseded);
	expect(content.environmentId).toBe("prod");
	expect(content.subjects).toEqual([{ knowledgeEntityId: undefined, knowledgeRelationshipId: "rel" }]);
	expect(content.playbookId).toBe("playbook");

	const asCaveat = contentFromForm({ ...form, kind: "caveat" }, subject, superseded);
	expect(asCaveat.playbookId).toBeUndefined();
});
