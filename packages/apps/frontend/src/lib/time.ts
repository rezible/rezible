import { timeDisplay, type TimeDisplaySettings } from "$lib/time-display.svelte";

const SECOND_MS = 1000;
const MINUTE_MS = 60 * SECOND_MS;
const HOUR_MS = 60 * MINUTE_MS;
const DAY_MS = 24 * HOUR_MS;

const UNAVAILABLE_TIME = "Time unavailable";

const ABSOLUTE_TIME_OPTIONS: Intl.DateTimeFormatOptions = {
	year: "numeric",
	month: "short",
	day: "numeric",
	hour: "2-digit",
	minute: "2-digit",
	timeZoneName: "short",
};

const formatters = new Map<string, Intl.DateTimeFormat>();

function getFormatter(timeZone: string, options: Intl.DateTimeFormatOptions) {
	const key = `${timeZone}|${JSON.stringify(options)}`;
	let formatter = formatters.get(key);
	if (!formatter) {
		formatter = new Intl.DateTimeFormat("en-GB", { ...options, timeZone });
		formatters.set(key, formatter);
	}
	return formatter;
}

function parseTime(value: string | null | undefined) {
	if (!value) {
		return undefined;
	}

	const date = new Date(value);
	if (!Number.isFinite(date.getTime()) || date.getUTCFullYear() < 1900) {
		return undefined;
	}

	return date;
}

export function isValidTime(value: string | null | undefined): value is string {
	return parseTime(value) !== undefined;
}

/**
 * Formats a time as its date, 24-hour time and short zone name, such as "15 Dec 2026, 05:02 UTC", or
 * "Time unavailable". Call it in templates or `$derived` values so the output follows the display settings.
 */
export function formatTime(
	value: string | null | undefined,
	settings: TimeDisplaySettings = timeDisplay.settings
): string {
	const date = parseTime(value);
	if (!date) {
		return UNAVAILABLE_TIME;
	}

	return getFormatter(settings.timeZone, {
		...ABSOLUTE_TIME_OPTIONS,
		hourCycle: settings.hourCycle ?? "h23",
	}).format(date);
}

/**
 * Formats a time for a list row, in the display timezone and without a zone name: the time alone ("17:43") when
 * it falls today, the day and month ("14 May") earlier this year, and the full date ("14 May 2025") otherwise.
 * Pair it with `formatTime` as the element's title, which names the zone.
 */
export function formatCompactTime(
	value: string | null | undefined,
	settings: TimeDisplaySettings = timeDisplay.settings,
	now = Date.now()
): string {
	const date = parseTime(value);
	if (!date) {
		return UNAVAILABLE_TIME;
	}

	const timeZone = settings.timeZone;
	const nowDate = new Date(now);

	const dayFormatter = getFormatter(timeZone, { year: "numeric", month: "2-digit", day: "2-digit" });
	if (dayFormatter.format(date) === dayFormatter.format(nowDate)) {
		return getFormatter(timeZone, {
			hour: "2-digit",
			minute: "2-digit",
			hourCycle: settings.hourCycle ?? "h23",
		}).format(date);
	}

	const yearFormatter = getFormatter(timeZone, { year: "numeric" });
	if (yearFormatter.format(date) === yearFormatter.format(nowDate)) {
		return getFormatter(timeZone, { month: "short", day: "numeric" }).format(date);
	}

	return getFormatter(timeZone, { year: "numeric", month: "short", day: "numeric" }).format(date);
}

/**
 * Formats a time relative to `now` when under 24 hours ("just now", "12m ago", "4h ago"), and falls back
 * to short date + clock time ("14 Dec, 19:12" or "14 Dec 2025, 19:12") once 24 hours have passed.
 */
export function formatRelativeTime(
	value: string | null | undefined,
	settings: TimeDisplaySettings = timeDisplay.settings,
	now = Date.now()
): string {
	const date = parseTime(value);
	if (!date) {
		return UNAVAILABLE_TIME;
	}

	const diff = now - date.getTime();
	if (diff >= 0 && diff < DAY_MS) {
		if (diff < MINUTE_MS) {
			return "just now";
		}
		if (diff < HOUR_MS) {
			return `${Math.floor(diff / MINUTE_MS)}m ago`;
		}
		return `${Math.floor(diff / HOUR_MS)}h ago`;
	}

	return formatShortDateTime(value, settings, now);
}

/** Formats clock time only ("21:38") in the display timezone, for event logs and timelines. */
export function formatClockTime(
	value: string | null | undefined,
	settings: TimeDisplaySettings = timeDisplay.settings
): string {
	const date = parseTime(value);
	if (!date) {
		return UNAVAILABLE_TIME;
	}

	return getFormatter(settings.timeZone, {
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: settings.hourCycle ?? "h23",
	}).format(date);
}

/** Formats a short date + clock time ("15 Dec, 21:42", adding year if not the current year). */
export function formatShortDateTime(
	value: string | null | undefined,
	settings: TimeDisplaySettings = timeDisplay.settings,
	now = Date.now()
): string {
	const date = parseTime(value);
	if (!date) {
		return UNAVAILABLE_TIME;
	}

	const timeZone = settings.timeZone;
	const yearFormatter = getFormatter(timeZone, { year: "numeric" });
	const sameYear = yearFormatter.format(date) === yearFormatter.format(new Date(now));

	const options: Intl.DateTimeFormatOptions = {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: settings.hourCycle ?? "h23",
	};
	if (!sameYear) {
		options.year = "numeric";
	}

	return getFormatter(timeZone, options).format(date);
}

// A full RFC 3339 timestamp: date, "T", hours and minutes, optional seconds and fraction, and "Z" or an offset.
const RFC3339_TIMESTAMP = /\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:[Zz]|[+-]\d{2}:\d{2})/g;
const RFC3339_TIMESTAMP_AT_START = new RegExp(`^(?:${RFC3339_TIMESTAMP.source})`);

/** A run of generated prose: plain text, or an instant written as an RFC 3339 timestamp. */
export type ProseSegment = { kind: "text"; text: string } | { kind: "time"; value: string };

/**
 * Splits generated prose into text and the valid RFC 3339 timestamps within it, in order. Matches that are not
 * valid times stay in the text. Text without timestamps is a single text segment.
 */
export function splitProseTimes(text: string): ProseSegment[] {
	const segments: ProseSegment[] = [];
	let textStart = 0;

	for (const match of text.matchAll(RFC3339_TIMESTAMP)) {
		const value = match[0];
		if (!isValidTime(value)) {
			continue;
		}

		if (match.index > textStart) {
			segments.push({ kind: "text", text: text.slice(textStart, match.index) });
		}
		segments.push({ kind: "time", value });
		textStart = match.index + value.length;
	}

	if (textStart < text.length || segments.length === 0) {
		segments.push({ kind: "text", text: text.slice(textStart) });
	}

	return segments;
}

/** The index of the first text that looks like an RFC 3339 timestamp, or -1. The match may not be a valid time. */
export function findProseTimeCandidate(text: string): number {
	return text.search(RFC3339_TIMESTAMP);
}

/** The valid RFC 3339 timestamp at the very start of the text, if there is one. */
export function readProseTimeAtStart(text: string): string | undefined {
	const match = RFC3339_TIMESTAMP_AT_START.exec(text);
	if (!match || !isValidTime(match[0])) {
		return undefined;
	}

	return match[0];
}

/** "45 s", "23 min", "4 h 5 min", "3 d 2 h". Undefined when start is invalid or end < start. End defaults to now. */
export function formatDuration(
	start: string | null | undefined,
	end?: string | null,
	now = Date.now()
): string | undefined {
	const startDate = parseTime(start);
	if (!startDate) {
		return undefined;
	}

	let endMs = now;
	if (end) {
		const endDate = parseTime(end);
		if (!endDate) {
			return undefined;
		}
		endMs = endDate.getTime();
	}

	const duration = endMs - startDate.getTime();
	if (duration < 0) {
		return undefined;
	}

	if (duration < MINUTE_MS) {
		return `${Math.floor(duration / SECOND_MS)} s`;
	}
	if (duration < HOUR_MS) {
		return `${Math.floor(duration / MINUTE_MS)} min`;
	}
	if (duration < DAY_MS) {
		const hours = Math.floor(duration / HOUR_MS);
		const minutes = Math.floor((duration % HOUR_MS) / MINUTE_MS);
		if (minutes === 0) {
			return `${hours} h`;
		}
		return `${hours} h ${minutes} min`;
	}

	const days = Math.floor(duration / DAY_MS);
	const hours = Math.floor((duration % DAY_MS) / HOUR_MS);
	if (hours === 0) {
		return `${days} d`;
	}
	return `${days} d ${hours} h`;
}
