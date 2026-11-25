<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";
	import RiCloseLine from "remixicon-svelte/icons/close-line";
	import { watch } from "runed";

	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import * as AlertDialog from "$components/ui/alert-dialog";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import { Input } from "$components/ui/input";
	import { Label } from "$components/ui/label";
	import { Spinner } from "$components/ui/spinner";
	import type { Environment, EnvironmentSegment } from "$lib/api";

	import SettingsFormActions from "../settings-form-actions/SettingsFormActions.svelte";
	import { EnvironmentSegmentsController } from "./environmentSegments.svelte";

	type Props = {
		environment: Environment;
	};
	const { environment }: Props = $props();

	const ctrl = new EnvironmentSegmentsController(
		() => environment.id,
		() => environment.attributes.segments
	);
	const idPrefix = $derived(`environment-segments-${environment.id}`);

	// Keep the name while the dialog animates closed.
	let archivedName = $state("");
	watch(
		() => ctrl.archiveCandidate,
		(candidate) => {
			if (candidate) {
				archivedName = candidate.attributes.displayName;
			}
		}
	);
</script>

<div class="grid gap-2">
	<div class="flex items-center justify-between gap-2">
		<div class="grid gap-0.5">
			<Label>Segments</Label>
			<p class="text-sm text-muted-foreground">
				Parts of the environment that run alongside each other, such as regions, cells or clusters.
			</p>
		</div>
		{#if !ctrl.addingSegment}
			<Button size="sm" variant="outline" onclick={() => ctrl.openNewSegment(null)}>
				<RiAddLine data-icon="inline-start" />
				Add segment
			</Button>
		{/if}
	</div>

	{#if ctrl.error}
		<InlineAlert bind:error={ctrl.error} />
	{/if}

	<fieldset disabled={ctrl.saving} class="grid min-w-0 gap-2">
		{#if ctrl.newSegmentParent === null}
			{@render newSegmentForm()}
		{/if}
		{#if ctrl.rows.length === 0}
			<p class="text-sm text-muted-foreground">No segments.</p>
		{:else}
			<ul class="flex flex-col">
				{#each ctrl.rows as row (row.segment.id)}
					<li
						class="border-t py-1.5 first:border-t-0"
						style:padding-left={`${row.depth * 1.25}rem`}
					>
						{@render segmentRow(row.segment)}
						{#if ctrl.newSegmentParent === row.segment.id}
							{@render newSegmentForm()}
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	</fieldset>
</div>

{@render archiveDialog()}

{#snippet newSegmentForm()}
	{@const parentName = ctrl.parentName(ctrl.newSegmentParent)}
	<div class="flex flex-wrap items-end gap-2 border p-3">
		<div class="grid w-48 gap-1.5">
			<Label for={`${idPrefix}-new-name`}>
				{#if parentName}
					Segment of {parentName}
				{:else}
					Display name
				{/if}
			</Label>
			<Input
				id={`${idPrefix}-new-name`}
				value={ctrl.newSegmentName}
				oninput={(event) => ctrl.setNewSegmentName(event.currentTarget.value)}
			/>
		</div>
		<div class="grid w-40 gap-1.5">
			<Label for={`${idPrefix}-new-alias`}>Alias</Label>
			<Input
				id={`${idPrefix}-new-alias`}
				class="font-mono text-xs"
				placeholder="None"
				value={ctrl.newSegmentAlias}
				oninput={(event) => ctrl.setNewSegmentAlias(event.currentTarget.value)}
			/>
		</div>
		<SettingsFormActions
			onSave={ctrl.createSegment}
			onCancel={ctrl.closeNewSegment}
			dirty={true}
			pending={ctrl.saving}
			saveDisabled={!ctrl.newSegmentName.trim()}
			saveLabel="Add"
			cancelRequiresChanges={false}
		/>
	</div>
{/snippet}

{#snippet segmentRow(segment: EnvironmentSegment)}
	<div class="flex min-h-9 flex-wrap items-center gap-2">
		{#if ctrl.renamingId === segment.id}
			<Input class="h-8 w-48" aria-label="Segment name" bind:value={ctrl.renameValue} />
			<SettingsFormActions
				onSave={ctrl.saveRename}
				onCancel={ctrl.closeRename}
				dirty={ctrl.renameValue.trim() !== segment.attributes.displayName}
				pending={ctrl.saving}
				saveDisabled={!ctrl.renameValue.trim()}
				cancelRequiresChanges={false}
			/>
		{:else}
			<span class="text-sm font-medium">{segment.attributes.displayName}</span>
		{/if}
		<ul class="flex flex-wrap gap-1">
			{#each segment.attributes.aliases as alias (alias.id)}
				<li>
					<Badge variant="outline" class="gap-1 font-mono">
						{alias.value}
						<button
							type="button"
							aria-label={`Remove the alias ${alias.value}`}
							onclick={() => ctrl.removeAlias(alias)}
						>
							<RiCloseLine class="size-3" />
						</button>
					</Badge>
				</li>
			{/each}
		</ul>
		<div class="ml-auto flex flex-wrap gap-1">
			<Button size="sm" variant="ghost" onclick={() => ctrl.openAlias(segment)}>Add alias</Button>
			<Button size="sm" variant="ghost" onclick={() => ctrl.openNewSegment(segment.id)}>
				Add segment
			</Button>
			<Button size="sm" variant="ghost" onclick={() => ctrl.openRename(segment)}>Rename</Button>
			<Button size="sm" variant="ghost" onclick={() => ctrl.requestArchive(segment)}>Archive</Button>
		</div>
	</div>
	{#if ctrl.aliasSegmentId === segment.id}
		<div class="flex max-w-md gap-2 pt-1">
			<Input
				class="font-mono text-xs"
				aria-label={`Alias of ${segment.attributes.displayName}`}
				placeholder="Add an alias"
				bind:value={ctrl.aliasInput}
			/>
			<Button variant="outline" disabled={!ctrl.aliasInputValue} onclick={ctrl.saveAlias}>Add</Button>
			<Button variant="ghost" onclick={ctrl.closeAlias}>Cancel</Button>
		</div>
	{/if}
{/snippet}

{#snippet archiveDialog()}
	<AlertDialog.Root
		bind:open={
			() => !!ctrl.archiveCandidate,
			(open) => {
				if (!open) {
					ctrl.cancelArchive();
				}
			}
		}
	>
		<AlertDialog.Content>
			<AlertDialog.Header>
				<AlertDialog.Title>Archive {archivedName}?</AlertDialog.Title>
				<AlertDialog.Description>
					The segments beneath it are archived too, and their aliases are removed. Archiving cannot
					be undone, and history is kept.
				</AlertDialog.Description>
			</AlertDialog.Header>

			{#if ctrl.archiveError}
				<InlineAlert error={ctrl.archiveError} dismissable={false} />
			{/if}

			<AlertDialog.Footer>
				<AlertDialog.Cancel disabled={ctrl.archiving}>Cancel</AlertDialog.Cancel>
				<Button variant="destructive" disabled={ctrl.archiving} onclick={ctrl.confirmArchive}>
					{#if ctrl.archiving}
						<Spinner />
					{/if}
					Archive
				</Button>
			</AlertDialog.Footer>
		</AlertDialog.Content>
	</AlertDialog.Root>
{/snippet}
