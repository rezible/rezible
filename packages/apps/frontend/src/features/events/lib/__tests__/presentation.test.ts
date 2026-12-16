import { expect, test } from "bun:test";
import type { Event } from "$lib/api";
import { eventAttributeEntries, eventRowPresentation } from "../presentation";

function event(kind: string, attributes: unknown): Event {
	return {
		id: "event-1",
		attributes: {
			kind,
			attributes: btoa(JSON.stringify(attributes)),
			occurredAt: "2026-05-14T12:00:00Z",
			receivedAt: "2026-05-14T12:00:01Z",
			providerEventRef: "ref",
			providerEventSource: "source",
			resourceRef: { provider: "demo", providerNamespace: "demo", resourceRef: "demo:alert:latency" },
		},
	};
}

test("an event's own name is the title and its identifier is secondary", () => {
	const row = eventRowPresentation(event("code_change", { display_name: "Raise search timeout" }));

	expect(row.title).toBe("Raise search timeout");
	expect(row.identifier).toBe("demo:alert:latency");
});

test("an event without a name falls back to its identifier as the title", () => {
	const row = eventRowPresentation(event("deployment", { status: "started" }));

	expect(row.title).toBe("demo:alert:latency");
	expect(row.identifier).toBeUndefined();
});

test("an event's attributes list text as it is and other values as JSON", () => {
	const entries = eventAttributeEntries(
		event("deployment", { status: "started", replicas: 3, labels: { a: "b" } })
	);

	expect(entries).toEqual([
		{ key: "status", value: "started" },
		{ key: "replicas", value: "3" },
		{ key: "labels", value: '{"a":"b"}' },
	]);
});

test("an event whose attributes cannot be read lists none", () => {
	const unreadable = event("deployment", {});
	unreadable.attributes.attributes = "not base64 json";

	expect(eventAttributeEntries(unreadable)).toEqual([]);
});
