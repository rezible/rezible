<script lang="ts">
	import RiFlaskLine from "remixicon-svelte/icons/flask-line";
	import RiLinkUnlink from "remixicon-svelte/icons/link-unlink";
	import RiRefreshLine from "remixicon-svelte/icons/refresh-line";

	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import * as Card from "$components/ui/card";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import * as Empty from "$components/ui/empty";
	import { Spinner } from "$components/ui/spinner";

	import IntegrationEnvironments from "../../integration-environments/IntegrationEnvironments.svelte";
	import { useIntegrationDataSyncController } from "../../integration-datasync-dialog/controller.svelte";
	import { useIntegrationProviderController } from "../controller.svelte";

	const integrationName = "demo";

	const ctrl = useIntegrationProviderController();
	const sync = useIntegrationDataSyncController();

	// Demo data is one connection per organization.
	const installation = $derived(ctrl.integrations.installationsFor(integrationName).at(0));
	const capabilities = $derived(installation?.attributes.capabilities ?? []);
	const canSync = $derived(capabilities.includes("event_sync"));
	const reportsEnvironments = $derived(capabilities.includes("environments"));

	const canInstall = $derived(ctrl.integrations.canInstall(integrationName));
	const pending = $derived(ctrl.installPendingName === integrationName);
	const installError = $derived(ctrl.installErrorFor(integrationName));

	const install = () => {
		ctrl.install(integrationName, {});
	};
</script>

<Card.Root>
	<Card.Header>
		<SectionHeading title="Sample data" />
		{#if installation}
			<Card.Action class="flex flex-wrap items-center gap-2">
				<Badge variant="secondary">Connected</Badge>
				{#if canSync}
					<Button variant="outline" size="sm" onclick={() => sync.openFor(installation)}>
						<RiRefreshLine />
						Sync
					</Button>
				{/if}
				<Button
					variant="outline"
					size="sm"
					class="text-destructive"
					onclick={() => ctrl.requestRemoval(installation)}
				>
					<RiLinkUnlink />
					Disconnect
				</Button>
			</Card.Action>
		{/if}
	</Card.Header>

	<Card.Content class="flex flex-col gap-4">
		{#if installation}
			{#if reportsEnvironments}
				<IntegrationEnvironments {installation} />
			{/if}
		{:else}
			<Empty.Root class="border">
				<Empty.Header>
					<Empty.Media variant="icon">
						<RiFlaskLine />
					</Empty.Media>
					<Empty.Title>Demo data is not installed</Empty.Title>
					{#if !canInstall}
						<Empty.Description>Demo data is not available in this deployment.</Empty.Description>
					{/if}
				</Empty.Header>
				{#if canInstall}
					<Empty.Content>
						<Button disabled={pending} onclick={install}>
							{#if pending}
								<Spinner />
							{/if}
							Install demo data
						</Button>
					</Empty.Content>
				{/if}
			</Empty.Root>
		{/if}

		{#if installError}
			<InlineAlert error={installError} dismissable={false} />
		{/if}
	</Card.Content>
</Card.Root>
