import {
	getUserSessionOptions,
	getUserSessionPreferencesOptions,
	type ApiError,
	updateUserSessionPreferencesMutation,
} from "$lib/api";
import { browserTimeZone } from "$lib/time";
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
	timezone = $state("");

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
				this.timezone =
					preferences.timezone || this.session.orgPreferences?.timezone || browserTimeZone();
			}
		);
	}

	saveProfile() {
		this.updatePreferencesMut.mutate({
			body: { attributes: { name: this.name.trim(), timezone: this.timezone.trim() } },
		});
	}
}

const ctx = new Context<UserSettingsController>("UserSettingsController");
export const initUserSettingsController = () => ctx.set(new UserSettingsController());
