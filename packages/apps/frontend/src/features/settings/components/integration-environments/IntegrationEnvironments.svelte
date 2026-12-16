<script lang="ts">
	import type { IntegrationInstallation, UnresolvedEnvironmentAlias } from "$lib/api";
	import { resolve } from "$app/paths";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Button } from "$components/ui/button";
	import * as Field from "$components/ui/field";
	import { Input } from "$components/ui/input";
	import * as NativeSelect from "$components/ui/native-select";
	import { Skeleton } from "$components/ui/skeleton";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";

	import SettingsFormActions from "../settings-form-actions/SettingsFormActions.svelte";
	import {
		IntegrationEnvironmentsController,
		newEnvironmentOption,
		noDefaultOption,
	} from "./integrationEnvironments.svelte";

	type Props = {
		installation: IntegrationInstallation;
	};
	const { installation }: Props = $props();

	const ctrl = new IntegrationEnvironmentsController(() => installation.id);
	const idPrefix = $derived(`integration-environments-${installation.id}`);
</script>

<section class="flex flex-col gap-4 border-t pt-4" aria-labelledby={`${idPrefix}-heading`}>
	<div class="flex flex-col gap-1">
		<SectionHeading id={`${idPrefix}-heading`} title="Environments" level={3} />
		<p class="text-sm text-muted-foreground">
			Reported environment names map to the
			<a class="underline underline-offset-4" href={resolve("/settings/environments")}>environment</a>
			they are an alias of.
		</p>
	</div>

	{#if ctrl.error}
		<InlineAlert bind:error={ctrl.error} />
	{/if}

	<LoadingQueryWrapper query={ctrl.environmentsQuery} feedback="quiet">
		{#snippet loading()}
			<Skeleton class="h-32 w-full" />
		{/snippet}
		{#snippet error()}
			<span>Environments could not be loaded.</span>
		{/snippet}
		{#snippet view()}
			<LoadingQueryWrapper query={ctrl.settingsQuery} feedback="quiet">
				{#snippet loading()}
					<Skeleton class="h-32 w-full" />
				{/snippet}
				{#snippet error()}
					<span>Environment settings could not be loaded.</span>
				{/snippet}
				{#snippet view()}
					<fieldset disabled={ctrl.saving} class="flex min-w-0 flex-col gap-4">
						{@render defaultForm()}
						{@render unresolvedList()}
					</fieldset>
				{/snippet}
			</LoadingQueryWrapper>
		{/snippet}
	</LoadingQueryWrapper>
</section>

{#snippet environmentOptions()}
	{#each ctrl.environments as environment (environment.id)}
		<NativeSelect.Option value={environment.id}>{environment.attributes.displayName}</NativeSelect.Option>
	{/each}
{/snippet}

{#snippet defaultForm()}
	{@const draft = ctrl.defaultDraft}
	<div class="flex flex-col gap-2">
		<div class="flex flex-wrap items-end gap-2">
			<Field.Field class="w-56">
				<Field.Label for={`${idPrefix}-default`}>Default environment</Field.Label>
				<NativeSelect.Root
					id={`${idPrefix}-default`}
					class="w-full"
					bind:value={draft.value.environmentId}
				>
					<NativeSelect.Option value={noDefaultOption}>None</NativeSelect.Option>
					{@render environmentOptions()}
				</NativeSelect.Root>
			</Field.Field>
			<SettingsFormActions
				onSave={ctrl.saveDefault}
				onCancel={draft.cancel}
				dirty={draft.dirty}
				pending={ctrl.saving}
			/>
		</div>
		<p class="text-sm text-muted-foreground">
			Events that report no environment are assigned to this environment.
		</p>
	</div>
{/snippet}

{#snippet aliasForm()}
	{@const draft = ctrl.aliasDraft}
	<div class="flex flex-wrap items-end gap-2 border p-3">
		<Field.Field class="w-48">
			<Field.Label for={`${idPrefix}-alias-value`}>Value</Field.Label>
			<Input
				id={`${idPrefix}-alias-value`}
				class="font-mono text-xs"
				value={draft.value.value}
				disabled
			/>
		</Field.Field>
		<Field.Field class="w-48">
			<Field.Label for={`${idPrefix}-alias-target`}>Alias of</Field.Label>
			<NativeSelect.Root id={`${idPrefix}-alias-target`} class="w-full" bind:value={draft.value.target}>
				<NativeSelect.Option value="" disabled>Choose…</NativeSelect.Option>
				{#if ctrl.aliasEnvironment}
					{#each ctrl.aliasSegments as row (row.segment.id)}
						<NativeSelect.Option value={row.segment.id}>
							{"— ".repeat(row.depth)}{row.segment.attributes.displayName}
						</NativeSelect.Option>
					{/each}
					<NativeSelect.Option value={newEnvironmentOption}>
						A new segment of {ctrl.aliasEnvironment.attributes.displayName}
					</NativeSelect.Option>
				{:else}
					{@render environmentOptions()}
					<NativeSelect.Option value={newEnvironmentOption}>
						A new passive environment
					</NativeSelect.Option>
				{/if}
			</NativeSelect.Root>
		</Field.Field>
		{#if ctrl.aliasCreates}
			<Field.Field class="w-48">
				<Field.Label for={`${idPrefix}-alias-name`}>Display name</Field.Label>
				<Input id={`${idPrefix}-alias-name`} bind:value={draft.value.displayName} />
			</Field.Field>
		{/if}
		<SettingsFormActions
			onSave={ctrl.saveAlias}
			onCancel={ctrl.closeAlias}
			dirty={draft.dirty}
			pending={ctrl.saving}
			saveDisabled={!ctrl.aliasComplete}
			saveLabel="Add alias"
			cancelRequiresChanges={false}
		/>
	</div>
{/snippet}

{#snippet unresolvedList()}
	<div class="flex flex-col gap-2">
		<h4 class="text-sm font-medium">Unresolved values</h4>
		{#if ctrl.unresolved.length === 0}
			<p class="text-sm text-muted-foreground">No unresolved values to review.</p>
		{:else}
			<p class="text-sm text-muted-foreground">
				Events whose environment named nothing were not recorded; events whose segment named nothing
				were recorded without one. An alias applies to later events. A new passive environment keeps a
				value such as <span class="font-mono">dev</span>
				quiet.
			</p>
			{#if ctrl.addingAlias}
				{@render aliasForm()}
			{/if}
			<ul class="flex flex-col">
				{#each ctrl.unresolved as unresolved (unresolved.id)}
					{@render unresolvedRow(unresolved)}
				{/each}
			</ul>
		{/if}
		{#if ctrl.unresolvedEvents > 0}
			<p class="text-xs text-muted-foreground">{ctrl.unresolvedTotal}</p>
		{/if}
	</div>
{/snippet}

{#snippet unresolvedRow(unresolved: UnresolvedEnvironmentAlias)}
	{@const resolution = ctrl.unresolvedResolution(unresolved)}
	<li class="flex min-h-10 flex-wrap items-center gap-3 border-t py-1.5 first:border-t-0">
		<div class="grid min-w-0 flex-1 gap-0.5">
			<span class="truncate font-mono text-xs">{ctrl.unresolvedLabel(unresolved)}</span>
			<span class="text-xs text-muted-foreground">
				{#if ctrl.unresolvedScope(unresolved)}
					{ctrl.unresolvedScope(unresolved)} ·
				{/if}
				{ctrl.unresolvedSeen(unresolved)}
			</span>
		</div>
		<div class="flex flex-wrap gap-1">
			{#if resolution === "alias"}
				<Button size="sm" variant="outline" onclick={() => ctrl.openAlias(unresolved)}>
					Add as alias
				</Button>
			{:else if resolution === "set_default"}
				<span class="text-xs text-muted-foreground">Set a default environment above.</span>
			{:else}
				<span class="text-xs text-muted-foreground">
					Cannot be an alias: no letter or digit, or too long.
				</span>
			{/if}
		</div>
	</li>
{/snippet}
