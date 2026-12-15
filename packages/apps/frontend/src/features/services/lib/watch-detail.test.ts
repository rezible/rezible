import { expect, test } from "bun:test";
import type { WatchAttributes, WatchDetail } from "$lib/api";
import { confirmationOutcomeText, windowLabel } from "./watch-detail";
import { formatTime } from "$lib/time";

function attributes(
	windowKind: WatchAttributes["windowKind"],
	edit: Partial<WatchAttributes> = {}
): WatchAttributes {
	return {
		autoWatchDefinitionId: "watch",
		changePointId: "deployment",
		scope: { environmentId: "production", entityId: "checkout" },
		startsAt: "2026-11-25T10:10:00Z",
		endsAt: "2026-11-25T15:17:00Z",
		mode: "shadow",
		status: "watching",
		deployment: { rolloutStatus: "succeeded", finishedAt: "2026-11-25T10:10:00Z" },
		windowKind,
		baselineStart: "2026-11-25T09:10:00Z",
		baselineEnd: "2026-11-25T10:10:00Z",
		evaluationStart: "2026-11-25T10:10:00Z",
		evaluationEnd: "2026-11-25T11:10:00Z",
		evaluationProvisional: false,
		check: { kind: "provider_read" },
		overlappingChangePointIds: [],
		readsConsumed: 0,
		baseline: { requests: 0, errors: 0, readBuckets: 0, scheduledBuckets: 12 },
		evaluation: { scheduledBuckets: 12, recordedBuckets: 0, assessableBuckets: 0 },
		...edit,
	};
}

test("windowLabel names the phases the windows came from and what arrived later", () => {
	expect(windowLabel(attributes("finish_only"))).toContain("may include rollout traffic");

	const lateStart = attributes("finish_only", {
		deployment: {
			rolloutStatus: "succeeded",
			startedAt: "2026-11-25T10:00:00Z",
			finishedAt: "2026-11-25T10:10:00Z",
		},
	});
	expect(windowLabel(lateStart)).toContain("start arrived later");

	expect(windowLabel(attributes("start_only", { evaluationProvisional: true }))).toContain(
		"Finish unknown"
	);
	expect(windowLabel(attributes("start_only"))).toContain("arrived later");
});

test("confirmationOutcomeText states the recorded notice decision and the watch's recovery", () => {
	const detail = (finding: WatchDetail["finding"], edit: Partial<WatchAttributes>) =>
		({ attributes: attributes("start_and_finish", edit), finding }) as WatchDetail;
	const allowed = { id: "f-1", confirmedAt: "2026-10-07T12:20:00Z", notice: "allowed" as const };

	expect(
		confirmationOutcomeText(
			detail(allowed, { status: "regression", recoveryEndsAt: "2026-10-07T16:20:00Z" })
		)
	).toBe(`a notice was allowed; watching for recovery until ${formatTime("2026-10-07T16:20:00Z")}`);
	expect(
		confirmationOutcomeText(
			detail(allowed, { status: "recovered", regressionFinishedAt: "2026-10-07T13:30:00Z" })
		)
	).toBe(`a notice was allowed; it recovered by ${formatTime("2026-10-07T13:30:00Z")}`);
	expect(
		confirmationOutcomeText(
			detail(
				{ ...allowed, notice: "suppressed", suppressionReason: "definition_shadow" },
				{ status: "recovery_unverified", regressionFinishedAt: "2026-10-07T16:20:00Z" }
			)
		)
	).toBe(
		`the definition was in shadow mode, so no notice was sent; recovery unverified, not seen to recover by ${formatTime("2026-10-07T16:20:00Z")}`
	);
});
