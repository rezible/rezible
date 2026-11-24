import { expect, test } from "bun:test";
import type { InvestigationAttributes, SituationAttributes } from "$lib/api";
import {
	activeHoldUntil,
	hypothesisStatus,
	investigationRunStatus,
	investigationLine,
	investigationUpdateNotice,
	longRunningStatus,
	mergedIntoLink,
	situationStatus,
	situationSummaryTimes,
	TRANSCRIPT_PRUNED_MESSAGE,
} from "./status";

const at = "2026-05-14T04:45:00Z";
const DAY_MS = 24 * 60 * 60 * 1000;

const situation = (attributes: Partial<SituationAttributes>) => attributes as SituationAttributes;
const investigation = (attributes: Partial<InvestigationAttributes>) => attributes as InvestigationAttributes;
const turn = (status: "queued" | "running" | "completed" | "failed" | "aborted") => ({ id: "turn", status });

test("situationStatus precedence: closed, muted, raised, watching", () => {
	const cases: [Partial<SituationAttributes>, string, string, string | undefined][] = [
		[
			{ stage: "closed", closedAt: at, closeReason: "closed", mutedAt: at },
			"Closed",
			"neutral",
			"Closed by a person",
		],
		[
			{ stage: "closed", closedAt: at, closeReason: "stabilized" },
			"Closed",
			"neutral",
			"Signals stopped",
		],
		[
			{ stage: "closed", closedAt: at, closeReason: "expired" },
			"Closed",
			"neutral",
			"Expired while watching",
		],
		[{ stage: "closed", closedAt: at, closeReason: "merged" }, "Closed", "neutral", "Merged"],
		[{ stage: "closed", closedAt: at, closeReason: "dismissed" }, "Closed", "neutral", "Dismissed"],
		[
			{ stage: "raised", mutedAt: at, muteReason: "not_noteworthy" },
			"Muted",
			"neutral",
			"Not noteworthy",
		],
		[{ stage: "candidate", mutedAt: at, muteReason: "expected" }, "Muted", "neutral", "Expected"],
		[{ stage: "raised", raisedAt: at }, "Raised", "warning", undefined],
		[{ stage: "candidate" }, "Watching", "neutral", undefined],
		[{ stage: "candidate", investigationId: "inv" }, "Watching", "neutral", undefined],
	];
	for (const [attributes, label, tone, description] of cases) {
		const status = situationStatus(situation(attributes));
		expect([status.label, status.tone, status.description]).toEqual([label, tone, description]);
	}
});

test("mergedIntoLink links a merged situation to its target", () => {
	const mergedInto = { id: "target", reference: "SIT-123", title: "Checkout errors" };

	expect(
		mergedIntoLink(situation({ stage: "closed", closedAt: at, closeReason: "merged", mergedInto }))
	).toEqual({ label: "Merged into SIT-123", ref: "SIT-123" });
	expect(
		mergedIntoLink(situation({ stage: "closed", closedAt: at, closeReason: "stabilized" }))
	).toBeUndefined();
});

test("longRunningStatus marks only open, unmuted situations raised over a day ago", () => {
	const now = Date.parse(at);
	const dayAgo = new Date(now - DAY_MS).toISOString();
	const overDayAgo = new Date(now - DAY_MS - 1).toISOString();

	expect(longRunningStatus(situation({ stage: "raised", raisedAt: overDayAgo }), now)?.label).toBe(
		"Long-running"
	);
	expect(longRunningStatus(situation({ stage: "raised", raisedAt: dayAgo }), now)).toBeUndefined();
	expect(longRunningStatus(situation({ stage: "candidate" }), now)).toBeUndefined();
	expect(
		longRunningStatus(situation({ stage: "raised", raisedAt: overDayAgo, mutedAt: at }), now)
	).toBeUndefined();
	expect(
		longRunningStatus(situation({ stage: "closed", raisedAt: overDayAgo, closedAt: at }), now)
	).toBeUndefined();
});

test("activeHoldUntil protects only before the deadline", () => {
	const now = Date.parse(at);
	const later = new Date(now + 1).toISOString();

	expect(activeHoldUntil(situation({ holdUntil: later }), now)).toBe(later);
	expect(activeHoldUntil(situation({ holdUntil: at }), now)).toBeUndefined();
	expect(activeHoldUntil(situation({ holdUntil: new Date(now - 1).toISOString() }), now)).toBeUndefined();
	expect(activeHoldUntil(situation({}), now)).toBeUndefined();
	expect(activeHoldUntil(situation({ holdUntil: later, closedAt: at }), now)).toBeUndefined();
});

test("situationSummaryTimes: first observation, then closed, muted, raised or watching", () => {
	const cases: [Partial<SituationAttributes>, string][] = [
		[{ closedAt: at, mutedAt: at, raisedAt: at }, "closed"],
		[{ mutedAt: at, raisedAt: at }, "muted"],
		[{ raisedAt: at }, "raised"],
		[{}, "watching"],
	];
	for (const [attributes, state] of cases) {
		const times = situationSummaryTimes(situation({ openedAt: at, createdAt: at, ...attributes }));
		expect(times.map((time) => time.key)).toEqual(["first-observation", state]);
	}
});

test("investigationRunStatus prefers the active turn", () => {
	const cases: [Partial<InvestigationAttributes> | undefined, string, string][] = [
		[{ activeTurn: turn("queued"), latestTurn: turn("failed") }, "Queued", "neutral"],
		[{ activeTurn: turn("running") }, "Running", "info"],
		[{ activeTurn: null, latestTurn: turn("completed") }, "Completed", "success"],
		[{ activeTurn: null, latestTurn: turn("failed") }, "Failed", "danger"],
		[{ activeTurn: null, latestTurn: turn("aborted") }, "Stopped", "neutral"],
		[{ activeTurn: null, latestTurn: null }, "Not started", "neutral"],
		[undefined, "Not started", "neutral"],
	];
	for (const [attributes, label, tone] of cases) {
		const status = investigationRunStatus(attributes ? investigation(attributes) : undefined);
		expect([status.label, status.tone]).toEqual([label, tone]);
	}
});

const failedTurn = { ...turn("failed"), finishedAt: at };

function updateNotice(
	attributes: Partial<InvestigationAttributes>,
	options: { reported?: boolean; held?: "watching" | "closed"; budgetUsed?: string } = {}
) {
	const loaded = investigation({ activeTurn: null, pendingEvidenceRevisions: 0, ...attributes });
	return investigationUpdateNotice(loaded, options.reported ?? false, options.held, options.budgetUsed);
}

test("investigationUpdateNotice: an update in progress offers nothing, even while automatic updates are paused", () => {
	const notice = updateNotice({
		state: "in_progress",
		activeTurn: turn("running"),
		pendingEvidenceRevisions: 2,
		automaticUpdatesPaused: true,
	});

	expect(notice?.status.label).toBe("Running");
	expect(notice?.offerUpdate).toBe(false);
});

test("investigationUpdateNotice: a failed or stopped investigation keeps its status and offers an update for pending evidence", () => {
	const cases: [Partial<InvestigationAttributes>, string][] = [
		[{ state: "failed", latestTurn: failedTurn, automaticUpdatesPaused: true }, "Failed"],
		[{ state: "stopped", latestTurn: turn("aborted") }, "Stopped"],
	];
	for (const [attributes, label] of cases) {
		const withPending = updateNotice({ ...attributes, pendingEvidenceRevisions: 2 });
		expect([withPending?.status.label, withPending?.offerUpdate]).toEqual([label, true]);
		expect(withPending?.pendingMessage).toBeDefined();

		const withoutPending = updateNotice(attributes);
		expect([withoutPending?.status.label, withoutPending?.offerUpdate]).toEqual([label, false]);
		expect(withoutPending?.pendingMessage).toBeUndefined();
	}
});

test("investigationUpdateNotice: a failure names its time and, after a report, that the latest update failed", () => {
	const failed = updateNotice({ state: "failed", latestTurn: failedTurn });
	const failedAfterReport = updateNotice({ state: "failed", latestTurn: failedTurn }, { reported: true });

	expect(failed?.at).toBe(at);
	expect(failed?.message).not.toBe(failedAfterReport?.message);
	expect(failedAfterReport?.message).toContain("latest update failed");
});

test("investigationUpdateNotice: pending evidence after a finished run is pending, or paused while automatic updates are", () => {
	const pending = updateNotice({
		state: "no_report",
		latestTurn: turn("completed"),
		pendingEvidenceRevisions: 2,
	});
	const paused = updateNotice({
		state: "no_report",
		latestTurn: turn("completed"),
		pendingEvidenceRevisions: 2,
		automaticUpdatesPaused: true,
	});

	expect([pending?.status.label, pending?.offerUpdate]).toEqual(["Pending", true]);
	expect(pending?.pendingMessage).toContain("2 evidence changes");
	expect([paused?.status.label, paused?.offerUpdate]).toEqual(["Paused", true]);
});

test("investigationUpdateNotice: without pending evidence a finished run is current as of its evidence", () => {
	const current = updateNotice({
		state: "no_report",
		latestTurn: turn("completed"),
		evidenceCurrentAsOf: at,
	});

	expect([current?.status.label, current?.offerUpdate, current?.at]).toEqual(["Completed", false, at]);
	expect(current?.pendingMessage).toBeUndefined();
});

test("investigationUpdateNotice: a never-raised situation's investigation is brought up to date only while watched", () => {
	const held: Partial<InvestigationAttributes> = {
		state: "no_report",
		latestTurn: turn("completed"),
		evidenceCurrentAsOf: at,
	};
	const watching = updateNotice(held, { reported: true, held: "watching" });
	const closed = updateNotice(held, { reported: true, held: "closed" });

	expect([watching?.at, watching?.offerUpdate]).toEqual([at, false]);
	expect(watching?.messageEnd).toContain("raised");
	expect([closed?.at, closed?.messageEnd]).toEqual([at, "."]);
});

test("investigationUpdateNotice: a pruned investigation says so and offers no update, without the budget's line", () => {
	for (const pendingEvidenceRevisions of [0, 2]) {
		const pruned = updateNotice(
			{ state: "failed", latestTurn: failedTurn, pendingEvidenceRevisions, transcriptPrunedAt: at },
			{ budgetUsed: "Budget used." }
		);

		expect(pruned?.prunedMessage).toBe(TRANSCRIPT_PRUNED_MESSAGE);
		expect(pruned?.offerUpdate).toBe(false);
		expect(pruned?.budgetMessage).toBeUndefined();
	}
});

test("investigationUpdateNotice: while the budget is used, pending evidence is paused for it and the update stays offered", () => {
	const overBudget = updateNotice(
		{ state: "no_report", latestTurn: turn("completed"), pendingEvidenceRevisions: 2 },
		{ reported: true, budgetUsed: "Budget used." }
	);

	expect([overBudget?.status.label, overBudget?.offerUpdate]).toEqual(["Paused", true]);
	expect(overBudget?.budgetMessage).toBe("Budget used.");
	expect(overBudget?.pendingMessage).toContain("budget");
});

test("hypothesisStatus maps every status and falls back to Unknown", () => {
	const cases: [string, string, string][] = [
		["open", "Open", "neutral"],
		["supported", "Supported", "success"],
		["disproven", "Disproven", "neutral"],
		["inconclusive", "Inconclusive", "warning"],
		["something-else", "Unknown", "neutral"],
	];
	for (const [value, label, tone] of cases) {
		const status = hypothesisStatus(value);
		expect([status.label, status.tone]).toEqual([label, tone]);
	}
});

test("investigationLine states the investigation's state or why none started, led by the close once closed", () => {
	const latestTurn = { ...turn("completed"), finishedAt: at };
	const cases: [
		string,
		Partial<SituationAttributes>,
		InvestigationAttributes["state"] | undefined,
		string,
		string,
	][] = [
		["in progress", { investigationId: "inv" }, "in_progress", "In progress.", "In progress."],
		[
			"failed",
			{ investigationId: "inv" },
			"failed",
			"The investigation failed at",
			"Closed without a report. The investigation failed at",
		],
		[
			"stopped",
			{ investigationId: "inv" },
			"stopped",
			"The investigation was stopped at",
			"Closed without a report. The investigation was stopped at",
		],
		[
			"no report",
			{ investigationId: "inv" },
			"no_report",
			"The investigation finished at",
			"Closed without a report. The investigation finished at",
		],
		[
			"the limit, even when muted",
			{ investigationNotStartedReason: "automatic_limit", mutedAt: at },
			undefined,
			"Not started: Rezible had reached its hourly limit of automatic investigations.",
			"Closed without a report. Not started: Rezible had reached its hourly limit of automatic investigations.",
		],
		[
			"muted",
			{ mutedAt: at },
			undefined,
			"Not started: the situation is muted.",
			"Closed without a report. Not started: the situation is muted.",
		],
		["no reason", {}, undefined, "Not started.", "Closed without a report. Not started."],
	];
	for (const [name, attributes, state, open, closed] of cases) {
		const loaded = state ? investigation({ state, latestTurn }) : undefined;
		const openLine = investigationLine(situation({ stage: "raised", ...attributes }), loaded);
		expect([name, openLine.message]).toEqual([name, open]);
		const closedLine = investigationLine(
			situation({ stage: "closed", closedAt: at, ...attributes }),
			loaded
		);
		expect([name, closedLine.message]).toEqual([name, closed]);
	}
});
