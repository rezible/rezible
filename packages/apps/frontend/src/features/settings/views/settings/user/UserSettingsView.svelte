<script lang="ts">
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingIndicator from "$components/layout/loading-indicator/LoadingIndicator.svelte";
	import { Button } from "$components/ui/button";
	import * as Card from "$components/ui/card";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import { Input } from "$components/ui/input";
	import TimezoneSelectField from "$components/forms/timezone-select-field/TimezoneSelectField.svelte";
	import { Label } from "$components/ui/label";
	import * as NativeSelect from "$components/ui/native-select";
	import { resolve } from "$app/paths";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { AgentAccessTokens } from "$features/settings/components/agent-access-tokens";
	import type { ThemePreference, TimeFormat } from "$lib/user-preferences.svelte";
	import { initUserSettingsController } from "./controller.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";

	const view = initUserSettingsController();

	registerPageDescriptor(() => ({
		title: "Preferences",
		parents: [
			{ label: "Settings", path: resolve("/settings") },
			{ label: "Personal", path: resolve("/settings/user") },
		],
	}));
</script>

<PageCanvas>
	<div class="flex flex-col gap-4">
		{#if view.loading}
			<div class="flex items-center gap-2 text-sm text-muted-foreground">
				<LoadingIndicator />
				<span>Loading settings...</span>
			</div>
		{:else if view.error}
			<InlineAlert error={view.error} />
		{:else}
			{#if view.saveError}
				<InlineAlert error={view.saveError} />
			{/if}

			<Card.Root>
				<Card.Header>
					<SectionHeading title="Profile" />
				</Card.Header>
				<Card.Content class="grid max-w-md gap-3">
					<div class="grid gap-1.5">
						<Label for="user-name">Name</Label>
						<Input id="user-name" bind:value={view.name} />
					</div>
					<div class="grid gap-1.5">
						<Label for="user-email">Email</Label>
						<Input id="user-email" value={view.email} disabled />
					</div>
					<div class="grid gap-1.5">
						<Label for="user-timezone">Timezone</Label>
						<TimezoneSelectField
							id="user-timezone"
							bind:value={view.timezone}
							emptyLabel="Not set"
						/>
					</div>
					<div class="grid gap-1.5">
						<Label for="user-timezone-display">Show times in</Label>
						<NativeSelect.Root id="user-timezone-display" bind:value={view.timezoneDisplay}>
							<NativeSelect.Option value="user">My timezone</NativeSelect.Option>
							<NativeSelect.Option value="organization" disabled={!view.organizationTimeZone}>
								Organization timezone
							</NativeSelect.Option>
						</NativeSelect.Root>
					</div>
				</Card.Content>
				<Card.Footer>
					<Button onclick={() => view.saveProfile()} disabled={view.saving}>Save profile</Button>
				</Card.Footer>
			</Card.Root>

			<Card.Root>
				<Card.Header>
					<SectionHeading title="Appearance" />
				</Card.Header>
				<Card.Content class="grid max-w-xs gap-3">
					<div class="grid gap-1.5">
						<Label for="user-theme">Theme</Label>
						<NativeSelect.Root
							id="user-theme"
							value={view.theme}
							onchange={(event) => view.saveTheme(event.currentTarget.value as ThemePreference)}
						>
							<NativeSelect.Option value="system">System</NativeSelect.Option>
							<NativeSelect.Option value="light">Light</NativeSelect.Option>
							<NativeSelect.Option value="dark">Dark</NativeSelect.Option>
						</NativeSelect.Root>
					</div>
					<div class="grid gap-1.5">
						<Label for="user-time-format">Time format</Label>
						<NativeSelect.Root
							id="user-time-format"
							value={view.timeFormat}
							onchange={(event) => view.saveTimeFormat(event.currentTarget.value as TimeFormat)}
						>
							<NativeSelect.Option value="24h">24-hour</NativeSelect.Option>
							<NativeSelect.Option value="12h">12-hour</NativeSelect.Option>
						</NativeSelect.Root>
					</div>
				</Card.Content>
			</Card.Root>

			<AgentAccessTokens />
		{/if}
	</div>
</PageCanvas>
