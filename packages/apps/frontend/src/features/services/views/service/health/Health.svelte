<script lang="ts">
	import RiCheckLine from "remixicon-svelte/icons/check-line";

	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";
	import * as Card from "$components/ui/card";
	import * as NativeSelect from "$components/ui/native-select";
	import { Spinner } from "$components/ui/spinner";
	import {
		coverageText,
		currentVerdictStatus,
		healthSummaryReasons,
		profileStateText,
	} from "$features/services/lib/health";
	import type { EntityHealth } from "$lib/api";

	import CheckStatus from "./check-status/CheckStatus.svelte";
	import { initEntityHealthController } from "./controller.svelte";
	import HealthEditor from "./health-editor/HealthEditor.svelte";
	import HealthHistory from "./health-history/HealthHistory.svelte";

	type Props = {
		entityId: string;
		entityName: string;
	};
	const { entityId, entityName }: Props = $props();

	const ctrl = initEntityHealthController(
		() => entityId,
		() => entityName
	);

	const profileView = $derived(ctrl.profileView);
	const canOpenEditor = $derived(ctrl.canManage && !ctrl.editing && profileView !== undefined);
	const showProfileError = $derived(ctrl.canManage && ctrl.profileError !== undefined);
</script>

{#snippet summary(health: EntityHealth)}
	{@const summaryReasons = healthSummaryReasons(health)}
	<div class="flex flex-col gap-2">
		<div class="flex flex-wrap items-center gap-x-3 gap-y-1">
			<StatusBadge status={currentVerdictStatus(health.verdict)} />
			{#if health.total > 0}
				<span class="text-sm tabular-nums">{coverageText(health.covered, health.total)}</span>
			{/if}
			<span class="text-xs text-muted-foreground">{profileStateText(health)}</span>
			<span class="text-xs text-muted-foreground">
				as of <Timestamp value={health.asOf} />
			</span>
			{#if canOpenEditor}
				<Button
					variant="outline"
					size="sm"
					class="ml-auto"
					disabled={ctrl.openingEditor}
					onclick={ctrl.openEditor}
				>
					{#if ctrl.openingEditor}
						<Spinner data-icon="inline-start" />
					{/if}
					{profileView?.profile ? "Edit checks" : "Configure health"}
				</Button>
			{/if}
		</div>
		{#if summaryReasons.length > 0}
			<ul class="flex flex-col text-sm">
				{#each summaryReasons as reason (reason)}
					<li>{reason}</li>
				{/each}
			</ul>
		{/if}
	</div>
{/snippet}

{#snippet checks(health: EntityHealth)}
	{#if health.checks.length > 0}
		<section class="flex flex-col divide-y" aria-label="Current checks">
			{#each health.checks as status (status.check.id)}
				<CheckStatus {status} asOf={health.asOf} />
			{/each}
		</section>
	{/if}
{/snippet}

{#snippet content()}
	<LoadingQueryWrapper query={ctrl.healthQuery} feedback="quiet">
		{#snippet view(health)}
			{@render summary(health)}
		{/snippet}
	</LoadingQueryWrapper>
	{#if ctrl.savedNotice}
		<Alert.Root role="status">
			<RiCheckLine />
			<Alert.Title>{ctrl.savedNotice.title}</Alert.Title>
			<Alert.Description>{ctrl.savedNotice.detail}</Alert.Description>
			<Alert.Action>
				<Button size="sm" variant="ghost" onclick={ctrl.dismissSavedNotice}>Dismiss</Button>
			</Alert.Action>
		</Alert.Root>
	{/if}
	{#if showProfileError}
		<div role="alert" class="flex flex-col gap-2">
			<p class="text-sm">The health profile could not be loaded, so it cannot be edited.</p>
			<InlineAlert error={ctrl.profileError} dismissable={false} />
			<div>
				<Button size="sm" variant="outline" onclick={ctrl.retryProfile}>Retry</Button>
			</div>
		</div>
	{/if}
	{#if ctrl.editing && profileView}
		<div class="border-t pt-4">
			{#key ctrl.environmentId}
				<HealthEditor view={profileView} />
			{/key}
		</div>
	{/if}
	{#if ctrl.health}
		{@render checks(ctrl.health)}
	{/if}
	<div class="border-t pt-4">
		<HealthHistory />
	</div>
{/snippet}

<Card.Root>
	<Card.Header>
		<Card.Title>Health</Card.Title>
		<Card.Description>
			Whether {entityName} meets its declared error ratio objectives in one environment, from fresh evidence
			only. A pass covers only each check's scope.
		</Card.Description>
		{#if ctrl.environments.length > 0}
			<Card.Action>
				<NativeSelect.Root
					aria-label="Environment"
					class="w-48"
					value={ctrl.environmentId}
					onchange={(event) => ctrl.selectEnvironment(event.currentTarget.value)}
				>
					{#each ctrl.environments as environment (environment.id)}
						<NativeSelect.Option value={environment.id}>
							{environment.attributes.displayName}
						</NativeSelect.Option>
					{/each}
				</NativeSelect.Root>
			</Card.Action>
		{/if}
	</Card.Header>
	<Card.Content class="flex flex-col gap-4">
		<LoadingQueryWrapper
			query={ctrl.environmentsQuery}
			isEmpty={(environments) => environments.length === 0}
		>
			{#snippet empty()}
				<p class="text-sm text-muted-foreground">
					Health is judged per environment. No environment exists yet.
				</p>
			{/snippet}
			{#snippet view()}
				{@render content()}
			{/snippet}
		</LoadingQueryWrapper>
	</Card.Content>
</Card.Root>
