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

// A full RFC 3339 timestamp: date, "T", hours and minutes, optional seconds and fraction, and "Z" or an offset.
const RFC3339_TIMESTAMP = /\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:[Zz]|[+-]\d{2}:\d{2})/g;

/** Replaces each valid RFC 3339 timestamp in generated prose with `formatTime`'s text in the display timezone. */
export function formatProseTimes(text: string, settings: TimeDisplaySettings = timeDisplay.settings): string {
	return text.replace(RFC3339_TIMESTAMP, (value) => {
		if (!isValidTime(value)) {
			return value;
		}
		return formatTime(value, settings);
	});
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
