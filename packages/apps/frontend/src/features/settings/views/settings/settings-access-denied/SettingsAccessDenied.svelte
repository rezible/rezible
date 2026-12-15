<script lang="ts">
	import { resolve } from "$app/paths";
	import { Button } from "$components/ui/button";
	import * as Card from "$components/ui/card";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";

	registerPageDescriptor(() => ({
		title: "Access denied",
		parents: [{ label: "Preferences", path: resolve("/settings/user") }],
	}));
</script>

<PageCanvas>
	<Card.Root size="sm">
		<Card.Header>
			<SectionHeading title="Organization settings" />
			<Card.Description>You need administrator access to view this page.</Card.Description>
		</Card.Header>
		<Card.Footer>
			<Button href={resolve("/settings/user")}>Back to preferences</Button>
		</Card.Footer>
	</Card.Root>
</PageCanvas>
