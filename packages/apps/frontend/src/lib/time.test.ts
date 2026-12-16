import { expect, test } from "bun:test";
import { formatCompactTime, formatDuration, formatTime, splitProseTimes } from "./time";

const now = Date.parse("2026-05-14T12:00:00Z");
const before = (ms: number) => new Date(now - ms).toISOString();

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

const utc = { timeZone: "UTC" };

test("formatTime treats missing, empty, unparsable and zero times as unavailable", () => {
	for (const value of [undefined, null, "", "not a date", "0001-01-01T00:00:00Z"]) {
		expect(formatTime(value, utc)).toBe("Time unavailable");
	}
});

test("formatTime shows the date, 24-hour time and zone in the given timezone", () => {
	expect(formatTime("2026-12-15T05:02:00Z", utc)).toBe("15 Dec 2026, 05:02 UTC");
	expect(formatTime("2026-05-14T16:45:00Z", utc)).toBe("14 May 2026, 16:45 UTC");
	expect(formatTime("2026-05-14T16:45:00Z", { timeZone: "Asia/Tokyo" })).toBe("15 May 2026, 01:45 GMT+9");
});

test("formatTime uses a 12-hour clock when asked", () => {
	const twelveHour = { timeZone: "UTC", hourCycle: "h12" } as const;
	expect(formatTime("2026-05-14T16:45:00Z", twelveHour)).toMatch(/^14 May 2026, 0?4:45\s?pm UTC$/i);
});

test("formatDuration units", () => {
	const start = "2026-05-14T00:00:00Z";
	const at = (ms: number) => new Date(Date.parse(start) + ms).toISOString();

	expect(formatDuration(start, at(45 * SECOND))).toBe("45 s");
	expect(formatDuration(start, at(23 * MINUTE))).toBe("23 min");
	expect(formatDuration(start, at(4 * HOUR + 5 * MINUTE))).toBe("4 h 5 min");
	expect(formatDuration(start, at(4 * HOUR))).toBe("4 h");
	expect(formatDuration(start, at(3 * DAY + 2 * HOUR))).toBe("3 d 2 h");
	expect(formatDuration(start, at(3 * DAY))).toBe("3 d");
});

test("formatDuration rejects invalid ranges and defaults end to now", () => {
	expect(formatDuration(undefined, undefined, now)).toBeUndefined();
	expect(formatDuration("2026-05-14T12:00:00Z", "2026-05-14T11:00:00Z")).toBeUndefined();
	expect(formatDuration(before(30 * MINUTE), null, now)).toBe("30 min");
});

test("formatCompactTime shows the time alone for today in the display timezone", () => {
	const at = Date.parse("2026-12-15T09:00:00Z");
	expect(formatCompactTime("2026-12-15T07:30:00Z", utc, at)).toBe("07:30");
	// 23:30 UTC on the 14th is already the 15th in Perth.
	expect(formatCompactTime("2026-12-14T23:30:00Z", { timeZone: "Australia/Perth" }, at)).toBe("07:30");
	expect(formatCompactTime("2026-12-14T23:30:00Z", utc, at)).toBe("14 Dec");
});

test("formatCompactTime drops the year within the current year and keeps it otherwise", () => {
	const at = Date.parse("2026-12-15T09:00:00Z");
	expect(formatCompactTime("2026-05-14T16:45:00Z", utc, at)).toBe("14 May");
	expect(formatCompactTime("2025-05-14T16:45:00Z", utc, at)).toBe("14 May 2025");
	// The new year starts earlier in Tokyo than in UTC.
	const newYear = Date.parse("2027-01-01T01:00:00Z");
	expect(formatCompactTime("2026-12-31T10:00:00Z", { timeZone: "Asia/Tokyo" }, newYear)).toBe(
		"31 Dec 2026"
	);
	expect(formatCompactTime("2026-12-31T10:00:00Z", utc, newYear)).toBe("31 Dec 2026");
});

test("formatCompactTime treats invalid times as unavailable", () => {
	expect(formatCompactTime("not a date", utc)).toBe("Time unavailable");
});

test("splitProseTimes separates valid timestamps from the surrounding text", () => {
	expect(splitProseTimes("Opened 2026-12-15T07:30:00Z, not at 07:30Z or 2026-13-45T07:30:00Z.")).toEqual([
		{ kind: "text", text: "Opened " },
		{ kind: "time", value: "2026-12-15T07:30:00Z" },
		{ kind: "text", text: ", not at 07:30Z or 2026-13-45T07:30:00Z." },
	]);
});

test("splitProseTimes handles timestamps at the start and end of the text", () => {
	expect(splitProseTimes("2026-12-15T07:30:00Z until 2026-12-15T09:00:00+10:00")).toEqual([
		{ kind: "time", value: "2026-12-15T07:30:00Z" },
		{ kind: "text", text: " until " },
		{ kind: "time", value: "2026-12-15T09:00:00+10:00" },
	]);
});

test("splitProseTimes returns text without timestamps as one segment", () => {
	expect(splitProseTimes("No times here.")).toEqual([{ kind: "text", text: "No times here." }]);
});
