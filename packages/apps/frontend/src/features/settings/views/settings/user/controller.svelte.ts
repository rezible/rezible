import {
	getUserSessionOptions,
	getUserSessionPreferencesOptions,
	type ApiError,
	updateUserSessionPreferencesMutation,
} from "$lib/api";
import {
	applyTheme,
	type ThemePreference,
	type TimeFormat,
	type TimezoneDisplay,
} from "$lib/user-preferences.svelte";
import { useUserSessionState } from "$lib/user-session.svelte";
import { createMutation, createQuery, useQueryClient } from "@tanstack/svelte-query";
import { Context, watch } from "runed";

export class UserSettingsController {
	private session = useUserSessionState();
	private queryClient = useQueryClient();

	private preferencesQuery = createQuery(() => getUserSessionPreferencesOptions());
	preferences = $derived(this.preferencesQuery.data?.data);
	loading = $derived(this.preferencesQuery.isPending);
	error = $derived(this.preferencesQuery.error as ApiError | null);
	saveError = $state<ApiError>();

	name = $state("");
	email = $state("");
	/** The user's own timezone; empty when the user has not set one. */
	timezone = $state("");
	timezoneDisplay = $state<TimezoneDisplay>("user");
	theme = $state<ThemePreference>("system");
	timeFormat = $state<TimeFormat>("24h");

	organizationTimeZone = $derived(this.session.orgPreferences?.timezone);

	private updatePreferencesMut = createMutation(() => ({
		...updateUserSessionPreferencesMutation(),
		onSuccess: async () => {
			this.saveError = undefined;
			await this.queryClient.invalidateQueries({
				queryKey: getUserSessionPreferencesOptions().queryKey,
			});
			await this.queryClient.invalidateQueries({ queryKey: getUserSessionOptions().queryKey });
			this.session.refetch();
		},
		onError: (err) => {
			this.saveError = err;
		},
	}));
	saving = $derived(this.updatePreferencesMut.isPending);

	constructor() {
		watch(
			() => this.preferences,
			(preferences) => {
				if (!preferences) return;
				this.name = preferences.profile.name;
				this.email = preferences.profile.email;
				this.timezone = preferences.timezone ?? "";
				this.timezoneDisplay = preferences.timezoneDisplay;
				this.theme = preferences.theme;
				this.timeFormat = preferences.timeFormat;
			}
		);
	}

	saveProfile() {
		this.updatePreferencesMut.mutate({
			body: {
				attributes: {
					name: this.name.trim(),
					timezone: this.timezone.trim(),
					timezoneDisplay: this.timezoneDisplay,
				},
			},
		});
	}

	saveTheme = (theme: ThemePreference) => {
		this.theme = theme;
		applyTheme(theme);
		this.updatePreferencesMut.mutate({ body: { attributes: { theme } } });
	};

	saveTimeFormat = (timeFormat: TimeFormat) => {
		this.timeFormat = timeFormat;
		this.updatePreferencesMut.mutate({ body: { attributes: { timeFormat } } });
	};
}

const ctx = new Context<UserSettingsController>("UserSettingsController");
export const initUserSettingsController = () => ctx.set(new UserSettingsController());
