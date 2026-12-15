export type TimeDisplaySettings = {
	/** IANA timezone used for every formatted time. */
	timeZone: string;
	/** 12- or 24-hour clock; 24-hour when omitted. */
	hourCycle?: "h12" | "h23";
};

export function browserTimeZone() {
	return Intl.DateTimeFormat().resolvedOptions().timeZone;
}

const timeZoneValidity = new Map<string, boolean>();

function isValidTimeZone(timeZone: string) {
	const cached = timeZoneValidity.get(timeZone);
	if (cached !== undefined) {
		return cached;
	}

	let valid = true;
	try {
		new Intl.DateTimeFormat(undefined, { timeZone });
	} catch {
		valid = false;
	}
	timeZoneValidity.set(timeZone, valid);
	return valid;
}

/**
 * The app-wide time display settings. The preferences controller connects its settings once, before any view
 * renders, so reading `settings` in a template or `$derived` tracks the user's preferences. The app is a
 * single-page app without server rendering, so one module-level instance is safe.
 */
class TimeDisplay {
	private getSettings?: () => TimeDisplaySettings;

	connect(getSettings: () => TimeDisplaySettings) {
		this.getSettings = getSettings;
	}

	/** The connected settings. Without a connection, or with an invalid zone, the browser's timezone applies. */
	get settings(): TimeDisplaySettings {
		if (!this.getSettings) {
			return { timeZone: browserTimeZone() };
		}

		const settings = this.getSettings();
		if (!isValidTimeZone(settings.timeZone)) {
			return { ...settings, timeZone: browserTimeZone() };
		}
		return settings;
	}
}

export const timeDisplay = new TimeDisplay();
