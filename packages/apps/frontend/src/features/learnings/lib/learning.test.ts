import { expect, test } from "bun:test";
import type { OperationalLearningAttributes } from "$lib/api";
import { learningHealth } from "./learning";

const attributes = (
	overrides: Partial<OperationalLearningAttributes> = {}
): OperationalLearningAttributes => ({
	kind: "caveat",
	origin: "inferred",
	body: "Retries mask payment timeouts.",
	status: "active",
	confirmedAt: "2026-05-01T00:00:00Z",
	lastVerifiedAt: "2026-05-01T00:00:00Z",
	corroborationCount: 1,
	subjects: [],
	evidence: [],
	openContradictions: [],
	createdAt: "2026-05-01T00:00:00Z",
	...overrides,
});

test("an inactive learning shows its status whatever its health", () => {
	const disputedAt = "2026-05-02T00:00:00Z";
	expect(learningHealth(attributes({ status: "retired", disputedAt })).label).toBe("Retired");
	expect(learningHealth(attributes({ status: "superseded", disputedAt })).label).toBe("Superseded");
});

test("a dispute outranks a missing confirmation", () => {
	expect(
		learningHealth(attributes({ disputedAt: "2026-05-02T00:00:00Z", confirmedAt: undefined })).label
	).toBe("Disputed");
	expect(learningHealth(attributes({ confirmedAt: undefined })).label).toBe("Unconfirmed");
	expect(learningHealth(attributes()).label).toBe("Confirmed");
});
