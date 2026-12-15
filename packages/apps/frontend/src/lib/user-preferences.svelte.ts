import { createQuery } from "@tanstack/svelte-query";
import { Context, watch } from "runed";
import { resetMode, setMode } from "mode-watcher";
import { getUserSessionPreferencesOptions } from "$lib/api";
import { browserTimeZone, timeDisplay, type TimeDisplaySettings } from "$lib/time-display.svelte";
import { useUserSessionState } from "$lib/user-session.svelte";

export type TimezoneDisplay = "user" | "organization";
export type ThemePreference = "system" | "light" | "dark";
export type TimeFormat = "12h" | "24h";

/** Applies a theme preference to this browser. */
export function applyTheme(theme: ThemePreference) {
	if (theme === "system") {
		resetMode();
	} else {
		setMode(theme);
	}
}

/** The chosen timezone wins, then the other one, then the browser's. */
export function displayTimeZone(
	display: TimezoneDisplay,
	userTimeZone: string | undefined,
	organizationTimeZone: string | undefined
): string {
	let preferred = userTimeZone;
	let fallback = organizationTimeZone;
	if (display === "organization") {
		preferred = organizationTimeZone;
		fallback = userTimeZone;
	}
	return preferred ?? fallback ?? browserTimeZone();
}

export class UserPreferencesController {
	private session = useUserSessionState();
	private query = createQuery(() => ({
		...getUserSessionPreferencesOptions(),
		enabled: this.session.isAuthenticated,
	}));

	constructor() {
		timeDisplay.connect(() => this.displaySettings);

		watch(
			() => this.preferences?.theme,
			(theme) => {
				if (theme) {
					applyTheme(theme);
				}
			}
		);
	}

	private preferences = $derived.by(() => this.query.data?.data);

	ready = $derived.by(() => !this.session.isAuthenticated || !this.query.isPending);

	private userTimeZone = $derived(this.preferences?.timezone || undefined);
	private organizationTimeZone = $derived.by(() => this.session.orgPreferences?.timezone || undefined);
	private timezoneDisplay = $derived<TimezoneDisplay>(this.preferences?.timezoneDisplay ?? "user");

	private displaySettings: TimeDisplaySettings = $derived({
		timeZone: displayTimeZone(this.timezoneDisplay, this.userTimeZone, this.organizationTimeZone),
		hourCycle: this.preferences?.timeFormat === "12h" ? "h12" : "h23",
	});
}

const ctx = new Context<UserPreferencesController>("UserPreferencesController");
export const initUserPreferences = () => ctx.set(new UserPreferencesController());
export const useUserPreferences = () => ctx.get();
