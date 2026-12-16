<script lang="ts">
	import { resolve } from "$app/paths";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";

	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import { Button } from "$components/ui/button";
	import { Skeleton } from "$components/ui/skeleton";

	import { useIntegrationsController } from "$features/settings/lib/integrationsController.svelte";

	import IntegrationProviderCard from "./integration-provider-card/IntegrationProviderCard.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";

	const controller = useIntegrationsController();

	registerPageDescriptor(() => ({
		title: "Integrations",
		parents: [
			{ label: "Settings", path: resolve("/settings") },
			{ label: "Organization", path: resolve("/settings/organization") },
		],
	}));

	const hasProviders = $derived(controller.providers.length > 0);
</script>

<PageCanvas>
	<div class="@container flex w-full flex-col gap-4">
		{#if controller.loading}
			<div class="grid grid-cols-[repeat(auto-fill,minmax(22rem,1fr))] gap-4">
				{#each { length: 3 }, index (index)}
					<Skeleton class="h-44 w-full" />
				{/each}
			</div>
		{:else if controller.error}
			<div role="alert" class="space-y-2">
				<InlineAlert error={controller.error} dismissable={false} />
				<Button variant="outline" size="sm" onclick={() => controller.refresh()}>Try again</Button>
			</div>
		{:else if !hasProviders}
			<EmptyState
				variant="panel"
				message="No integrations available"
				detail="This deployment does not have any integrations enabled."
			/>
		{:else}
			<!-- Fill the width with as many columns as fit; when only one fits, center it at a readable width. -->
			<div
				class="grid w-full grid-cols-[repeat(auto-fill,minmax(22rem,1fr))] gap-4 @max-[45rem]:mx-auto @max-[45rem]:max-w-md @max-[45rem]:grid-cols-1"
			>
				{#each controller.providers as provider (provider.name)}
					<IntegrationProviderCard {provider} />
				{/each}
			</div>
		{/if}
	</div>
</PageCanvas>
