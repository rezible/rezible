import { expect, test } from "bun:test";
import type {
	ListSituationOutcomesResponseBody,
	SituationAction,
	SituationActionAttributes,
	SituationAttributes,
	SituationOutcome,
	SituationOutcomeAttributes,
} from "$lib/api";
import { actionRows, outcomePanel } from "./outcomes";

const situation = (attributes: Partial<SituationAttributes>) =>
	({ observations: [], ...attributes }) as SituationAttributes;

const action = (id: string, attributes: Partial<SituationActionAttributes>): SituationAction => ({
	id,
	attributes: {
		title: "Rolled back checkout",
		kind: "rollback",
		origin: "observed",
		remedialIntent: "none",
		occurredAt: "2026-06-01T10:00:00Z",
		subjects: [],
		...attributes,
	},
});

const outcome = (attributes: Partial<SituationOutcomeAttributes>): SituationOutcome => ({
	id: "outcome-1",
	attributes: {
		recoveryVerdict: "recovered",
		summary: "",
		evaluatedAt: "2026-06-01T11:00:00Z",
		...attributes,
	},
});

test("only an action nothing records as a fix can be marked as one", () => {
	const rows = actionRows(
		[
			action("routine", { remedialIntent: "none" }),
			action("revert", { remedialIntent: "revert" }),
			action("stated", { remedialIntent: "human_stated", origin: "human" }),
		],
		true
	);

	expect(rows.map((row) => row.canMarkRemedial)).toEqual([true, false, false]);
	expect(rows[0].remedial).toBeUndefined();
	expect(rows[1].remedial).toBeDefined();
});

test("a merged situation's actions cannot be marked", () => {
	const [row] = actionRows([action("routine", {})], false);

	expect(row.canMarkRemedial).toBe(false);
});

const listed = (
	recoverySource: ListSituationOutcomesResponseBody["recoverySource"],
	data: SituationOutcome[],
	defaultRecoveryVerdict?: ListSituationOutcomesResponseBody["defaultRecoveryVerdict"]
): ListSituationOutcomesResponseBody => ({ recoverySource, data, defaultRecoveryVerdict });

test("a measured recovery cannot be stated over", () => {
	const panel = outcomePanel(situation({}), listed("measured", [outcome({ watchId: "report-1" })]));

	expect(panel.rows[0].recovery.label).toBe("Recovered");
	expect(panel.rows.map((row) => row.source)).toEqual(["measured"]);
	expect(panel.canState).toBe(false);
	expect(panel.pendingLine).toBeUndefined();
});

test("a watched situation waits for its watch rather than offering a statement", () => {
	const panel = outcomePanel(situation({}), listed("watch_pending", []));

	expect(panel.rows).toEqual([]);
	expect(panel.pendingLine).toBeDefined();
	expect(panel.canState).toBe(false);
});

test("a situation without a watch can state its recovery, starting from what was stated", () => {
	const panel = outcomePanel(
		situation({}),
		listed("stated", [outcome({ recoveryVerdict: "unchanged_or_worse", summary: "Errors dropped" })])
	);

	expect(panel.canState).toBe(true);
	expect(panel.statedVerdict).toBe("unchanged_or_worse");
	expect(panel.statedSummary).toBe("Errors dropped");
	expect(panel.rows.map((row) => row.source)).toEqual(["stated"]);
});

test("an unwatched situation nobody stated shows the API's default verdict, not a statement", () => {
	const panel = outcomePanel(situation({}), listed("default_unknown", [], "unknown"));

	expect(panel.rows).toHaveLength(1);
	expect(panel.rows[0].source).toBe("default");
	expect(panel.rows[0].recovery.label).toBe("Recovery unknown");
	expect(panel.statedVerdict).toBeUndefined();
	expect(panel.canState).toBe(true);
	expect(panel.pendingLine).toBeUndefined();
});

test("a merged situation states nothing", () => {
	const merged = situation({ mergedInto: { id: "target" } as SituationAttributes["mergedInto"] });

	const panel = outcomePanel(merged, listed("default_unknown", [], "unknown"));

	expect(panel.canState).toBe(false);
});
