<script lang="ts">
	import * as Card from "$components/ui/card";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Skeleton } from "$components/ui/skeleton";
	import { resolve } from "$app/paths";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { initOrganizationSettingsViewController } from "./organizationSettingsController.svelte";

	const view = initOrganizationSettingsViewController();

	registerPageDescriptor(() => ({
		title: "Organization",
		parents: [{ label: "Settings", path: resolve("/settings") }],
	}));
</script>

<PageCanvas>
	<Card.Root>
		<Card.Header>
			<SectionHeading id="organization-settings-heading" title="Organization" />
		</Card.Header>
		<Card.Content>
			<div class="grid gap-1">
				<div class="text-sm font-medium text-muted-foreground">Name</div>
				<div>{view.orgName || "Organization"}</div>
			</div>
		</Card.Content>
	</Card.Root>

	<Card.Root>
		<Card.Header>
			<SectionHeading title="Investigation budget" />
		</Card.Header>
		<Card.Content>
			{#if view.budgetLoading}
				<Skeleton class="h-10 w-full" />
			{:else if view.budgetError}
				<InlineAlert error={view.budgetError} dismissable={false} />
			{:else if view.budgetUsage}
				<p class="text-sm text-muted-foreground">{view.budgetUsage}</p>
			{/if}
		</Card.Content>
	</Card.Root>
</PageCanvas>
