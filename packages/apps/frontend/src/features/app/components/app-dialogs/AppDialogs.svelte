<script lang="ts">
	import type { Snippet } from "svelte";
	import { useUserSessionState } from "$lib/user-session.svelte";
	import CreateIncidentDialog, {
		initIncidentCreateDialogController,
	} from "$features/incidents/components/create-incident-dialog";

	type Props = {
		children: Snippet;
	};
	const { children }: Props = $props();

	const session = useUserSessionState();
	// Declaring an incident is offered from several pages, so its dialog is shared.
	initIncidentCreateDialogController();
</script>

{@render children()}

{#if session.isSetup}
	<CreateIncidentDialog />
{/if}
