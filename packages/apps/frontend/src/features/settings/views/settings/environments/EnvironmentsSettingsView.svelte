<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";
	import RiCloseLine from "remixicon-svelte/icons/close-line";
	import RiPencilLine from "remixicon-svelte/icons/pencil-line";
	import { watch } from "runed";

	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import * as AlertDialog from "$components/ui/alert-dialog";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import * as Card from "$components/ui/card";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import { Checkbox } from "$components/ui/checkbox";
	import { Input } from "$components/ui/input";
	import { Label } from "$components/ui/label";
	import { Spinner } from "$components/ui/spinner";
	import { Switch } from "$components/ui/switch";
	import EnvironmentSegments from "$features/settings/components/environment-segments/EnvironmentSegments.svelte";
	import SettingsFormActions from "$features/settings/components/settings-form-actions/SettingsFormActions.svelte";
	import { resolve } from "$app/paths";
	import type { Environment } from "$lib/api";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";

	import { initEnvironmentsSettingsController } from "./controller.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";

	const controller = initEnvironmentsSettingsController();

	// Keep the name while the dialog animates closed.
	let archivedName = $state("");
	watch(
		() => controller.archiveCandidate,
		(candidate) => {
			if (candidate) {
				archivedName = candidate.attributes.displayName;
			}
		}
	);

	registerPageDescriptor(() => ({
		title: "Environments",
		parents: [
			{ label: "Settings", path: resolve("/settings") },
			{ label: "Organization", path: resolve("/settings/organization") },
		],
	}));
</script>

<PageCanvas>
	<div class="flex flex-col gap-4">
		{#if controller.saveError}
			<InlineAlert bind:error={controller.saveError} />
		{/if}

		<LoadingQueryWrapper query={controller.environmentsQuery}>
			{#snippet view()}
				<fieldset disabled={controller.saving} class="flex min-w-0 flex-col gap-4">
					<Card.Root>
						<Card.Header>
							<SectionHeading id="environments-settings-heading" title="Environments" />
							<Card.Description>
								The running copies of your system that alerts and deployments report. A
								reported value resolves to the environment it is an alias of, whichever
								integration reports it. Rezible opens situations only in watched environments.
							</Card.Description>
							{#if controller.canEdit && !controller.adding}
								<Card.Action>
									<Button size="sm" variant="outline" onclick={controller.openNew}>
										<RiAddLine data-icon="inline-start" />
										Add environment
									</Button>
								</Card.Action>
							{/if}
						</Card.Header>
						<Card.Content class="grid">
							{#if controller.adding}
								{@render newEnvironmentForm()}
							{:else if controller.environmentRows.length === 0}
								<p class="text-sm text-muted-foreground">No environments yet.</p>
							{/if}
							{#each controller.environmentRows as environment (environment.id)}
								{#if controller.editingId === environment.id}
									{@render environmentEditor(
										controller.environments.get(environment.id).value
									)}
								{:else}
									{@render environmentRow(environment)}
								{/if}
							{/each}
						</Card.Content>
					</Card.Root>
				</fieldset>
			{/snippet}
		</LoadingQueryWrapper>
	</div>
</PageCanvas>

{@render archiveDialog()}

{#snippet newEnvironmentForm()}
	{@const draft = controller.newEnvironment}
	<div class="grid gap-3 pb-3">
		<div class="grid max-w-2xl grid-cols-1 gap-3 sm:grid-cols-2">
			<div class="grid gap-1.5">
				<Label for="new-environment-name">Display name</Label>
				<Input
					id="new-environment-name"
					value={draft.value.displayName}
					oninput={(event) => controller.setNewDisplayName(event.currentTarget.value)}
				/>
			</div>
			<div class="grid gap-1.5">
				<Label for="new-environment-alias">Alias</Label>
				<Input
					id="new-environment-alias"
					class="font-mono text-xs"
					placeholder="None"
					value={draft.value.alias}
					oninput={(event) => controller.setNewAlias(event.currentTarget.value)}
				/>
				<span class="text-xs text-muted-foreground">A value tools report for this environment.</span>
			</div>
		</div>
		<label class="flex items-center gap-2 text-sm">
			<Checkbox bind:checked={draft.value.isProduction} />
			Production environment
		</label>
		<p class="text-sm text-muted-foreground">
			New environments start passive: Rezible opens no situations in them.
		</p>
		<SettingsFormActions
			onSave={() => controller.create()}
			onCancel={controller.closeNew}
			dirty={draft.dirty}
			pending={controller.saving}
			saveDisabled={!draft.value.displayName.trim()}
			saveLabel="Add"
			cancelRequiresChanges={false}
		/>
	</div>
{/snippet}

{#snippet environmentEditor(environment: Environment)}
	{@const idPrefix = `environment-${environment.id}`}
	{@const draft = controller.environments.get(environment.id)}
	{@const saved = controller.saved(environment.id)}
	<div class="grid gap-3 border-t py-3 first:border-t-0">
		<div class="grid max-w-md gap-1.5">
			<Label for={`${idPrefix}-name`}>Display name</Label>
			<Input id={`${idPrefix}-name`} bind:value={environment.attributes.displayName} />
		</div>
		<label class="flex items-center gap-2 text-sm">
			<Checkbox bind:checked={environment.attributes.isProduction} />
			Production environment
		</label>
		<div class="flex items-start justify-between gap-4">
			<div class="grid gap-1">
				<Label for={`${idPrefix}-watched`}>Watched</Label>
				<p class="text-sm text-muted-foreground">
					Open situations, run investigations and send notices for this environment.
				</p>
			</div>
			<Switch
				id={`${idPrefix}-watched`}
				bind:checked={
					() => environment.attributes.watchMode === "watched",
					(checked) => controller.setWatched(environment, checked)
				}
			/>
		</div>
		{@render aliasEditor(environment.id)}
		{#if saved}
			<EnvironmentSegments environment={saved} />
		{/if}
		<div class="flex flex-wrap items-center justify-between gap-2">
			<SettingsFormActions
				onSave={() => controller.update(environment)}
				onCancel={controller.closeEditor}
				dirty={draft.dirty}
				pending={controller.saving}
				saveDisabled={!environment.attributes.displayName.trim()}
				cancelRequiresChanges={false}
			/>
			<Button variant="outline" onclick={() => controller.requestArchive(environment)}>Archive</Button>
		</div>
	</div>
{/snippet}

{#snippet aliasEditor(environmentId: string)}
	{@const aliases = controller.aliasesOf(environmentId)}
	<div class="grid gap-1.5">
		<Label for={`environment-${environmentId}-alias`}>Aliases</Label>
		{#if aliases.length === 0}
			<p class="text-sm text-muted-foreground">
				No aliases. Only an integration's default resolves here.
			</p>
		{:else}
			<ul class="flex flex-wrap gap-1">
				{#each aliases as alias (alias.id)}
					<li>
						<Badge variant="outline" class="gap-1 font-mono">
							{alias.value}
							<button
								type="button"
								aria-label={`Remove the alias ${alias.value}`}
								onclick={() => controller.removeAlias(alias)}
							>
								<RiCloseLine class="size-3" />
							</button>
						</Badge>
					</li>
				{/each}
			</ul>
		{/if}
		<div class="flex max-w-md gap-2">
			<Input
				id={`environment-${environmentId}-alias`}
				class="font-mono text-xs"
				placeholder="Add an alias"
				bind:value={controller.aliasInput}
			/>
			<Button
				variant="outline"
				disabled={!controller.aliasInputValue}
				onclick={() => controller.addAlias(environmentId)}
			>
				Add
			</Button>
		</div>
	</div>
{/snippet}

{#snippet environmentRow(environment: Environment)}
	<div class="flex min-h-11 items-center gap-3 border-t py-2 first:border-t-0">
		<div class="grid min-w-0 flex-1 gap-0.5">
			<div class="flex flex-wrap items-center gap-2">
				<span class="text-sm font-medium">{environment.attributes.displayName}</span>
				{#if environment.attributes.isProduction}
					<Badge variant="secondary">Production</Badge>
				{/if}
				{#if environment.attributes.watchMode === "watched"}
					<Badge>Watched</Badge>
				{:else}
					<Badge variant="outline">Passive</Badge>
				{/if}
			</div>
			<span class="truncate font-mono text-xs text-muted-foreground">
				{controller.aliasesLabel(environment.id)}
			</span>
			{#if controller.segmentsLabel(environment.id)}
				<span class="text-xs text-muted-foreground">{controller.segmentsLabel(environment.id)}</span>
			{/if}
		</div>
		{#if controller.canEdit}
			<Button
				size="sm"
				variant="ghost"
				aria-label={`Edit ${environment.attributes.displayName}`}
				onclick={() => controller.edit(environment.id)}
			>
				<RiPencilLine data-icon="inline-start" />
				Edit
			</Button>
		{/if}
	</div>
{/snippet}

{#snippet archiveDialog()}
	<AlertDialog.Root
		bind:open={
			() => !!controller.archiveCandidate,
			(open) => {
				if (!open) {
					controller.cancelArchive();
				}
			}
		}
	>
		<AlertDialog.Content>
			<AlertDialog.Header>
				<AlertDialog.Title>Archive {archivedName}?</AlertDialog.Title>
				<AlertDialog.Description>
					Events that report this environment will stop resolving to it and appear as unresolved
					values. Its aliases are removed, so their values can name another environment. Archiving
					cannot be undone, and its history is kept.
				</AlertDialog.Description>
			</AlertDialog.Header>

			{#if controller.archiveError}
				<InlineAlert error={controller.archiveError} dismissable={false} />
			{/if}

			<AlertDialog.Footer>
				<AlertDialog.Cancel disabled={controller.archiving}>Cancel</AlertDialog.Cancel>
				<Button
					variant="destructive"
					disabled={controller.archiving}
					onclick={controller.confirmArchive}
				>
					{#if controller.archiving}
						<Spinner />
					{/if}
					Archive
				</Button>
			</AlertDialog.Footer>
		</AlertDialog.Content>
	</AlertDialog.Root>
{/snippet}
