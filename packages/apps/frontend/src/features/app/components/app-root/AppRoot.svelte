<script lang="ts">
	import type { Snippet } from "svelte";
	import { initAppShell } from "$lib/app-shell.svelte";
	import { initUserPreferences } from "$lib/user-preferences.svelte";
	import { initUserSessionState } from "$lib/user-session.svelte";
	import AppDialogs from "../app-dialogs/AppDialogs.svelte";
	import AppShell from "../app-shell/AppShell.svelte";

	type Props = {
		children: Snippet;
	};
	const { children }: Props = $props();

	initUserSessionState();
	initUserPreferences();
	initAppShell();
</script>

<AppDialogs>
	<AppShell>
		{@render children()}
	</AppShell>
</AppDialogs>
