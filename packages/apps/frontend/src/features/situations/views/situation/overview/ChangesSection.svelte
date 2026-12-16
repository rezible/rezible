<script lang="ts">
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import { Skeleton } from "$components/ui/skeleton";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import type { ChangesState, DeploymentView } from "$features/situations/lib/brief";
	import BriefServiceName from "./BriefServiceName.svelte";
	import { useSituationOverviewController } from "./controller.svelte";

	type Props = { state: ChangesState };
	const { state }: Props = $props();

	const controller = useSituationOverviewController();
</script>

{#snippet deploymentLink(deployment: DeploymentView)}
	{#if deployment.link?.kind === "url"}
		<a
			href={deployment.link.href}
			target="_blank"
			rel="noopener noreferrer"
			class="text-primary underline-offset-2 hover:underline"
		>
			{deployment.title}
		</a>
	{:else if deployment.link?.kind === "evidence"}
		{@const evidenceId = deployment.link.evidenceId}
		<Button
			variant="link"
			size="inline"
			onclick={(event) => controller.openDeploymentEvidence(evidenceId, event.currentTarget)}
		>
			{deployment.title}
		</Button>
	{:else}
		<span>{deployment.title}</span>
	{/if}
{/snippet}

{#snippet deploymentItem(deployment: DeploymentView)}
	<li class="flex flex-col gap-1.5 border-l-2 pl-3 text-sm">
		<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
			<span class="font-medium">{@render deploymentLink(deployment)}</span>
			<span class="text-muted-foreground">{deployment.environmentScope}</span>
			{#if deployment.relationLabel}
				<Badge variant="outline">{deployment.relationLabel}</Badge>
			{/if}
			{#if deployment.status}
				<Badge variant="outline">{deployment.status}</Badge>
			{/if}
			{#if deployment.afterOpened}
				<Badge variant="secondary">After the situation opened</Badge>
			{/if}
			<Timestamp value={deployment.deployedAt} style="compact" class="text-xs text-muted-foreground" />
		</div>
		{#if deployment.unlinkedReason}
			<p class="text-xs text-muted-foreground">{deployment.unlinkedReason}</p>
		{:else if deployment.mergedChanges.length === 0}
			<p class="text-xs text-muted-foreground">No merged changes were linked.</p>
		{:else}
			<ul class="flex flex-col gap-1 text-xs">
				{#each deployment.mergedChanges as change (change.id)}
					<li class="flex flex-wrap items-baseline gap-x-2">
						{#if change.href}
							<a
								href={change.href}
								target="_blank"
								rel="noopener noreferrer"
								class="text-primary underline-offset-2 wrap-anywhere hover:underline"
							>
								{change.title}
							</a>
						{:else}
							<span class="wrap-anywhere">{change.title}</span>
						{/if}
						<span class="text-muted-foreground">{change.detail}</span>
						<span class="text-muted-foreground">· {change.linkLabel}</span>
					</li>
				{/each}
			</ul>
			{#if deployment.mergedChangesCut}
				<p class="text-xs text-muted-foreground">More merged changes were linked than are listed.</p>
			{/if}
		{/if}
	</li>
{/snippet}

<section aria-labelledby="changes-title" class="flex flex-col gap-3">
	<SectionHeading id="changes-title" title="Changes" />

	{#if state.kind === "loading"}
		<div class="flex flex-col gap-2" aria-label="Loading changes">
			<Skeleton class="h-5 w-3/5" />
			<Skeleton class="h-5 w-2/5" />
		</div>
	{:else if state.kind === "error"}
		<div role="alert" class="flex flex-wrap items-center gap-3 text-sm">
			<span>Changes are unavailable.</span>
			<Button variant="outline" size="sm" onclick={controller.run.retryBrief}>Retry</Button>
		</div>
	{:else if state.kind === "no_services"}
		<Panel>
			<EmptyState
				variant="line"
				message="This situation has no services, so there are no deployments to list."
			/>
		</Panel>
	{:else if state.kind === "not_reported"}
		<Panel>
			<EmptyState
				variant="line"
				message="No integration reports deployments, so changes cannot be listed."
			/>
		</Panel>
	{:else if state.kind === "nothing_found"}
		<Panel>
			<EmptyState
				variant="line"
				message={`No deployments of these services were reported from ${state.window.label}.`}
				detail={`Services checked: ${state.services.map((service) => service.name).join(", ")}`}
			/>
		</Panel>
	{:else}
		<RowList label="Deployments by service">
			{#each state.services as service (service.id)}
				<li class="flex min-h-[60px] flex-col justify-center gap-2 px-4 py-3">
					<BriefServiceName {service} />
					{#if service.unavailableReason}
						<p class="text-xs text-muted-foreground">{service.unavailableReason}</p>
					{:else}
						{#if service.deployments.length === 0}
							<p class="text-xs text-muted-foreground">
								No deployments in this situation's environment in this window.
							</p>
						{:else}
							<ul class="flex flex-col gap-3">
								{#each service.deployments as deployment (deployment.id)}
									{@render deploymentItem(deployment)}
								{/each}
							</ul>
						{/if}
						{#if service.otherEnvironments.length > 0}
							<div class="flex flex-col gap-2">
								<h3 class="text-xs text-muted-foreground">In other environments</h3>
								<ul class="flex flex-col gap-3">
									{#each service.otherEnvironments as deployment (deployment.id)}
										{@render deploymentItem(deployment)}
									{/each}
								</ul>
							</div>
						{/if}
					{/if}
					{#each service.limits as limit (limit)}
						<p class="text-xs text-muted-foreground">{limit}</p>
					{/each}
				</li>
			{/each}
		</RowList>
		<p class="text-xs text-muted-foreground">Deployments from {state.window.label}.</p>
	{/if}
	{#if controller.run.briefRefreshFailed}
		<div role="status" class="flex items-center gap-3 text-xs text-muted-foreground">
			<span>Refresh failed. Showing previously loaded changes.</span>
			<Button variant="ghost" size="sm" onclick={controller.run.retryBrief}>Retry</Button>
		</div>
	{/if}
</section>
