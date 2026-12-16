<script lang="ts">
	import RiCheckLine from "remixicon-svelte/icons/check-line";

	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";
	import * as NativeSelect from "$components/ui/native-select";
	import { Spinner } from "$components/ui/spinner";
	import {
		coverageText,
		currentVerdictStatus,
		healthSummaryReasons,
		profileStateText,
	} from "$features/system/lib/health/health";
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
	const editorLabel = $derived(profileView?.profile ? "Edit checks" : "Configure health");
</script>

{#snippet editorButton()}
	<Button variant="outline" size="sm" disabled={ctrl.openingEditor} onclick={ctrl.openEditor}>
		{#if ctrl.openingEditor}
			<Spinner data-icon="inline-start" />
		{/if}
		{editorLabel}
	</Button>
{/snippet}

{#snippet headingActions()}
	{#if ctrl.environments.length > 0}
		<NativeSelect.Root
			size="sm"
			aria-label="Environment"
			value={ctrl.environmentId}
			onchange={(event) => ctrl.selectEnvironment(event.currentTarget.value)}
		>
			{#each ctrl.environments as environment (environment.id)}
				<NativeSelect.Option value={environment.id}>
					{environment.attributes.displayName}
				</NativeSelect.Option>
			{/each}
		</NativeSelect.Root>
	{/if}
	{#if canOpenEditor && ctrl.health?.profileState !== "unconfigured"}
		{@render editorButton()}
	{/if}
{/snippet}

{#snippet unconfigured()}
	<Panel>
		<EmptyState message={`No health checks in ${ctrl.environmentName}.`}>
			{#snippet actions()}
				{#if canOpenEditor}
					{@render editorButton()}
				{/if}
			{/snippet}
		</EmptyState>
	</Panel>
{/snippet}

{#snippet current(health: EntityHealth)}
	{@const summaryReasons = healthSummaryReasons(health)}
	<Panel padding="none" class="flex flex-col divide-y">
		<div class="flex flex-col gap-1.5 px-4 py-3">
			<div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
				<StatusBadge status={currentVerdictStatus(health.verdict)} />
				{#if health.total > 0}
					<span class="tabular-nums">{coverageText(health.covered, health.total)}</span>
				{/if}
				<span class="text-xs text-muted-foreground">
					{profileStateText(health)} · as of <Timestamp value={health.asOf} style="relative" />
				</span>
			</div>
			{#if summaryReasons.length > 0}
				<ul class="flex flex-col text-sm text-muted-foreground">
					{#each summaryReasons as reason (reason)}
						<li>{reason}</li>
					{/each}
				</ul>
			{/if}
		</div>
		{#each health.checks as status (status.check.id)}
			<div class="px-4">
				<CheckStatus {status} asOf={health.asOf} />
			</div>
		{/each}
	</Panel>
{/snippet}

{#snippet content()}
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
		<Panel>
			{#key ctrl.environmentId}
				<HealthEditor view={profileView} />
			{/key}
		</Panel>
	{:else}
		<LoadingQueryWrapper query={ctrl.healthQuery} feedback="quiet">
			{#snippet view(health)}
				{#if health.profileState === "unconfigured"}
					{@render unconfigured()}
				{:else}
					{@render current(health)}
				{/if}
			{/snippet}
		</LoadingQueryWrapper>
	{/if}
	<HealthHistory />
{/snippet}

<section aria-labelledby="health-title" class="flex flex-col gap-3">
	<SectionHeading id="health-title" title="Health" actions={headingActions} />
	<LoadingQueryWrapper query={ctrl.environmentsQuery} isEmpty={(environments) => environments.length === 0}>
		{#snippet empty()}
			<Panel>
				<EmptyState message="No environment exists yet." detail="Health is judged per environment." />
			</Panel>
		{/snippet}
		{#snippet view()}
			<!-- Blocks within the section sit further apart than the heading sits from its content. -->
			<div class="flex flex-col gap-6">
				{@render content()}
			</div>
		{/snippet}
	</LoadingQueryWrapper>
</section>
