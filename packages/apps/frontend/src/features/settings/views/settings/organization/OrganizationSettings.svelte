<script lang="ts">
	import * as Card from "$components/ui/card";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Skeleton } from "$components/ui/skeleton";
	import { resolve } from "$app/paths";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { initOrganizationSettingsViewController } from "./organizationSettingsController.svelte";

	const controller = initOrganizationSettingsViewController();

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
				<div>{controller.orgName || "Organization"}</div>
			</div>
		</Card.Content>
	</Card.Root>

	<Card.Root>
		<Card.Header>
			<SectionHeading title="Investigation budget" />
		</Card.Header>
		<Card.Content>
			<LoadingQueryWrapper query={controller.budgetQuery} feedback="quiet">
				{#snippet loading()}
					<Skeleton class="h-10 w-full" />
				{/snippet}
				{#snippet error()}
					<span>The investigation budget could not be loaded.</span>
				{/snippet}
				{#snippet view()}
					<p class="text-sm text-muted-foreground">{controller.budgetUsage}</p>
				{/snippet}
			</LoadingQueryWrapper>
		</Card.Content>
	</Card.Root>
</PageCanvas>
