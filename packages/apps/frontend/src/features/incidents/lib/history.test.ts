import { expect, test } from "bun:test";
import type { IncidentMilestone, SituationAction, SystemAnalysisEntry } from "$lib/api";
import { responseHistory } from "./history";

const milestone = (id: string, kind: string, timestamp: string) =>
	({ id, attributes: { kind, timestamp, description: "", source: "web" } }) as unknown as IncidentMilestone;

const action = (id: string, occurredAt: string, remedialIntent = "none") =>
	({
		id,
		attributes: {
			title: `Action ${id}`,
			kind: "rollback",
			origin: "human",
			occurredAt,
			remedialIntent,
			subjects: [],
		},
	}) as unknown as SituationAction;

const decision = (id: string, createdAt: string, occurredAt?: string) =>
	({
		id,
		attributes: { kind: "decision", title: `Decision ${id}`, createdAt, occurredAt },
	}) as SystemAnalysisEntry;

test("milestones, actions and decisions are merged oldest first, milestones first at the same time", () => {
	const history = responseHistory(
		[
			milestone("m2", "mitigation", "2026-01-01T10:30:00Z"),
			milestone("m1", "impact", "2026-01-01T10:00:00Z"),
		],
		[action("a1", "2026-01-01T10:30:00Z")],
		[
			decision("d1", "2026-01-01T12:00:00Z", "2026-01-01T10:10:00Z"),
			decision("d2", "2026-01-01T10:20:00Z"),
		]
	);
	expect(history.map((entry) => entry.key)).toEqual([
		"milestone:m1",
		"decision:d1",
		"decision:d2",
		"milestone:m2",
		"action:a1",
	]);
});

test("results are only what was recorded: a failed mitigation or an action stated as a fix", () => {
	const history = responseHistory(
		[
			milestone("m1", "impact", "2026-01-01T10:00:00Z"),
			milestone("m2", "mitigation", "2026-01-01T10:10:00Z"),
			milestone("m3", "impact", "2026-01-01T10:20:00Z"),
		],
		[action("a1", "2026-01-01T10:30:00Z", "human_stated"), action("a2", "2026-01-01T10:40:00Z")],
		[]
	);
	expect(history.map((entry) => [entry.key, entry.result])).toEqual([
		["milestone:m1", undefined],
		["milestone:m2", undefined],
		["milestone:m3", "Mitigation failed"],
		["action:a1", "Stated as a fix"],
		["action:a2", undefined],
	]);
});
