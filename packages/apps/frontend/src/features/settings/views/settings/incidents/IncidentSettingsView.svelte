<script lang="ts">
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import SettingsFormActions from "$features/settings/components/settings-form-actions/SettingsFormActions.svelte";
	import RiAddLine from "remixicon-svelte/icons/add-line";
	import RiPencilLine from "remixicon-svelte/icons/pencil-line";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import * as Card from "$components/ui/card";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import { Checkbox } from "$components/ui/checkbox";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import { incidentSeverityStatus } from "$features/incidents/lib/status";
	import { Input } from "$components/ui/input";
	import { Label } from "$components/ui/label";
	import { Switch } from "$components/ui/switch";
	import { Textarea } from "$components/ui/textarea";
	import { resolve } from "$app/paths";
	import type { IncidentSeverity } from "$lib/api";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import { initIncidentSettingsController } from "./controller.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";

	type SeverityFields = { name: string; rank: number; color: string; description: string };

	const controller = initIncidentSettingsController();

	registerPageDescriptor(() => ({
		title: "Incident management",
		parents: [
			{ label: "Settings", path: resolve("/settings") },
			{ label: "Organization", path: resolve("/settings/organization") },
		],
	}));
</script>

<PageCanvas>
	<div class="flex flex-col gap-4">
		{#if controller.saveError}
			<InlineAlert error={controller.saveError} />
		{/if}

		<Card.Root>
			<Card.Header>
				<SectionHeading id="incident-management-settings-heading" title="Incident management" />
				{#if !controller.incidentManagementEnabled}
					<Card.Action>
						<Badge variant="outline">Off</Badge>
					</Card.Action>
				{/if}
			</Card.Header>
			<Card.Content class="grid gap-3">
				{#if controller.toggleError}
					<InlineAlert bind:error={controller.toggleError} />
				{/if}
				<div class="flex items-start justify-between gap-4">
					<div class="grid gap-1">
						<Label for="incident-management-enabled">Run incidents in Rezible</Label>
						<p class="text-sm text-muted-foreground">
							On, people declare and reopen incidents on the web and through incident
							integrations. Off, nothing new is declared or reopened; open incidents can still
							be resolved, managed incidents stay editable, and incidents and their reviews are
							always available.
						</p>
					</div>
					{#if controller.showEnableToggle}
						<Switch
							id="incident-management-enabled"
							bind:checked={
								() => controller.incidentManagementEnabled,
								(checked) => controller.setIncidentManagementEnabled(checked)
							}
							disabled={controller.saving}
						/>
					{/if}
				</div>
				{#if controller.showIntegrationsStayInstalled}
					<p class="text-sm text-muted-foreground">
						Incident integrations stay installed. They keep working in open incidents' channels
						and reply that incident management is off when asked to declare.
					</p>
				{/if}
			</Card.Content>
		</Card.Root>

		{#if controller.showMetadata}
			<LoadingQueryWrapper query={controller.metadataQuery}>
				{#snippet view()}
					<fieldset disabled={controller.saving} class="flex min-w-0 flex-col gap-4">
						<Card.Root>
							<Card.Header>
								<SectionHeading title="Severities" />
								{#if controller.canEdit && controller.adding !== "severity"}
									<Card.Action>
										<Button
											size="sm"
											variant="outline"
											onclick={() => controller.openNew("severity")}
										>
											<RiAddLine data-icon="inline-start" />
											Add severity
										</Button>
									</Card.Action>
								{/if}
							</Card.Header>
							<Card.Content class="grid">
								{#if controller.adding === "severity"}
									<div class="grid gap-3 pb-3">
										{@render severityFields("new-severity", controller.newSeverity.value)}
										<SettingsFormActions
											onSave={() => controller.createSeverity()}
											onCancel={() => controller.closeNew("severity")}
											dirty={controller.newSeverity.dirty}
											pending={controller.saving}
											saveLabel="Add"
											cancelRequiresChanges={false}
										/>
									</div>
								{:else if controller.severityRows.length === 0}
									<p class="text-sm text-muted-foreground">No severities yet.</p>
								{/if}
								{#each controller.severityRows as severity (severity.id)}
									{#if controller.editing.severity === severity.id}
										{@const draft = controller.severities.get(severity.id)}
										<div class="grid gap-3 border-t py-3 first:border-t-0">
											{@render severityFields(
												`severity-${severity.id}`,
												draft.value.attributes
											)}
											{@render archiveField(
												`severity-${severity.id}`,
												draft.value.attributes
											)}
											<SettingsFormActions
												onSave={() => controller.updateSeverity(draft.value)}
												onCancel={() => controller.closeEditor("severity")}
												dirty={draft.dirty}
												pending={controller.saving}
												cancelRequiresChanges={false}
											/>
										</div>
									{:else}
										{@render severityRow(severity)}
									{/if}
								{/each}
							</Card.Content>
						</Card.Root>

						<Card.Root>
							<Card.Header>
								<SectionHeading title="Types" />
								{#if controller.canEdit && controller.adding !== "type"}
									<Card.Action>
										<Button
											size="sm"
											variant="outline"
											onclick={() => controller.openNew("type")}
										>
											<RiAddLine data-icon="inline-start" />
											Add type
										</Button>
									</Card.Action>
								{/if}
							</Card.Header>
							<Card.Content class="grid">
								{#if controller.adding === "type"}
									<div class="grid gap-3 pb-3">
										<div class="grid max-w-md gap-1.5">
											<Label for="new-type-name">Name</Label>
											<Input id="new-type-name" bind:value={controller.newType.value} />
										</div>
										<SettingsFormActions
											onSave={() => controller.createType()}
											onCancel={() => controller.closeNew("type")}
											dirty={controller.newType.dirty}
											pending={controller.saving}
											saveLabel="Add"
											cancelRequiresChanges={false}
										/>
									</div>
								{:else if controller.types.savedItems.length === 0}
									<p class="text-sm text-muted-foreground">No types yet.</p>
								{/if}
								{#each controller.types.savedItems as type (type.id)}
									{#if controller.editing.type === type.id}
										{@const draft = controller.types.get(type.id)}
										<div class="grid gap-3 border-t py-3 first:border-t-0">
											<div class="grid max-w-md gap-1.5">
												<Label for={`type-${type.id}-name`}>Name</Label>
												<Input
													id={`type-${type.id}-name`}
													bind:value={draft.value.attributes.name}
												/>
											</div>
											{@render archiveField(`type-${type.id}`, draft.value.attributes)}
											<SettingsFormActions
												onSave={() => controller.updateType(draft.value)}
												onCancel={() => controller.closeEditor("type")}
												dirty={draft.dirty}
												pending={controller.saving}
												cancelRequiresChanges={false}
											/>
										</div>
									{:else}
										<div
											class="flex min-h-11 items-center gap-3 border-t py-2 first:border-t-0"
										>
											<span class="min-w-0 flex-1 text-sm font-medium">
												{type.attributes.name}
											</span>
											{#if type.attributes.archived}
												<Badge variant="outline">Archived</Badge>
											{/if}
											{@render editButton(type.attributes.name, () =>
												controller.edit("type", type.id)
											)}
										</div>
									{/if}
								{/each}
							</Card.Content>
						</Card.Root>

						<Card.Root>
							<Card.Header>
								<SectionHeading title="Roles" />
								{#if controller.canEdit && controller.adding !== "role"}
									<Card.Action>
										<Button
											size="sm"
											variant="outline"
											onclick={() => controller.openNew("role")}
										>
											<RiAddLine data-icon="inline-start" />
											Add role
										</Button>
									</Card.Action>
								{/if}
							</Card.Header>
							<Card.Content class="grid">
								{#if controller.adding === "role"}
									<div class="grid gap-3 pb-3">
										{@render roleFields(
											"new-role",
											controller.newRole.value,
											controller.newRoleLimitError
										)}
										<SettingsFormActions
											onSave={() => controller.createRole()}
											onCancel={() => controller.closeNew("role")}
											dirty={controller.newRole.dirty}
											pending={controller.saving}
											saveDisabled={!!controller.newRoleLimitError}
											saveLabel="Add"
											cancelRequiresChanges={false}
										/>
									</div>
								{:else if controller.roles.savedItems.length === 0}
									<p class="text-sm text-muted-foreground">No roles yet.</p>
								{/if}
								{#each controller.roles.savedItems as role (role.id)}
									{#if controller.editing.role === role.id}
										{@const draft = controller.roles.get(role.id)}
										{@const limitError = controller.roleLimitError(
											draft.value.attributes.maxAssignees
										)}
										<div class="grid gap-3 border-t py-3 first:border-t-0">
											{@render roleFields(
												`role-${role.id}`,
												draft.value.attributes,
												limitError
											)}
											{@render archiveField(`role-${role.id}`, draft.value.attributes)}
											<SettingsFormActions
												onSave={() => controller.updateRole(draft.value)}
												onCancel={() => controller.closeEditor("role")}
												dirty={draft.dirty}
												pending={controller.saving}
												saveDisabled={!!limitError}
												cancelRequiresChanges={false}
											/>
										</div>
									{:else}
										<div
											class="flex min-h-11 items-center gap-3 border-t py-2 first:border-t-0"
										>
											<div class="grid min-w-0 flex-1 gap-0.5">
												<span class="text-sm font-medium">
													{role.attributes.name}
												</span>
												<span class="text-xs text-muted-foreground">
													Max assignees: {role.attributes.maxAssignees ?? "any"}
												</span>
											</div>
											{#if role.attributes.archived}
												<Badge variant="outline">Archived</Badge>
											{/if}
											{@render editButton(role.attributes.name, () =>
												controller.edit("role", role.id)
											)}
										</div>
									{/if}
								{/each}
							</Card.Content>
						</Card.Root>

						<Card.Root>
							<Card.Header>
								<SectionHeading title="Tags" />
								{#if controller.canEdit && controller.adding !== "tag"}
									<Card.Action>
										<Button
											size="sm"
											variant="outline"
											onclick={() => controller.openNew("tag")}
										>
											<RiAddLine data-icon="inline-start" />
											Add tag
										</Button>
									</Card.Action>
								{/if}
							</Card.Header>
							<Card.Content class="grid">
								{#if controller.adding === "tag"}
									<div class="grid gap-3 pb-3">
										<div class="grid max-w-md gap-1.5">
											<Label for="new-tag-value">Tag</Label>
											<Input id="new-tag-value" bind:value={controller.newTag.value} />
										</div>
										<SettingsFormActions
											onSave={() => controller.createTag()}
											onCancel={() => controller.closeNew("tag")}
											dirty={controller.newTag.dirty}
											pending={controller.saving}
											saveLabel="Add"
											cancelRequiresChanges={false}
										/>
									</div>
								{:else if controller.tags.savedItems.length === 0}
									<p class="text-sm text-muted-foreground">No tags yet.</p>
								{/if}
								{#each controller.tags.savedItems as tag (tag.id)}
									{#if controller.editing.tag === tag.id}
										{@const draft = controller.tags.get(tag.id)}
										<div class="grid gap-3 border-t py-3 first:border-t-0">
											<div class="grid max-w-md gap-1.5">
												<Label for={`tag-${tag.id}-value`}>Tag</Label>
												<Input
													id={`tag-${tag.id}-value`}
													bind:value={draft.value.attributes.value}
												/>
											</div>
											{@render archiveField(`tag-${tag.id}`, draft.value.attributes)}
											<SettingsFormActions
												onSave={() => controller.updateTag(draft.value)}
												onCancel={() => controller.closeEditor("tag")}
												dirty={draft.dirty}
												pending={controller.saving}
												cancelRequiresChanges={false}
											/>
										</div>
									{:else}
										<div
											class="flex min-h-11 items-center gap-3 border-t py-2 first:border-t-0"
										>
											<span class="min-w-0 flex-1 text-sm font-medium">
												{tag.attributes.value}
											</span>
											{#if tag.attributes.archived}
												<Badge variant="outline">Archived</Badge>
											{/if}
											{@render editButton(tag.attributes.value, () =>
												controller.edit("tag", tag.id)
											)}
										</div>
									{/if}
								{/each}
							</Card.Content>
						</Card.Root>

						<Card.Root>
							<Card.Header>
								<SectionHeading title="Fields" />
								{#if controller.canEdit && controller.adding !== "field"}
									<Card.Action>
										<Button
											size="sm"
											variant="outline"
											onclick={() => controller.openNew("field")}
										>
											<RiAddLine data-icon="inline-start" />
											Add field
										</Button>
									</Card.Action>
								{/if}
							</Card.Header>
							<Card.Content class="grid">
								{#if controller.adding === "field"}
									<div class="grid gap-3 pb-3">
										<div class="grid max-w-md gap-1.5">
											<Label for="new-field-name">Name</Label>
											<Input
												id="new-field-name"
												bind:value={controller.newField.value.name}
											/>
										</div>
										<div class="grid gap-1.5">
											<Label for="new-field-options">Options</Label>
											<Input
												id="new-field-options"
												aria-describedby="new-field-options-help"
												bind:value={controller.newField.value.options}
											/>
											<p
												id="new-field-options-help"
												class="text-xs text-muted-foreground"
											>
												Separate options with commas.
											</p>
										</div>
										<SettingsFormActions
											onSave={() => controller.createField()}
											onCancel={() => controller.closeNew("field")}
											dirty={controller.newField.dirty}
											pending={controller.saving}
											saveLabel="Add"
											cancelRequiresChanges={false}
										/>
									</div>
								{:else if controller.fields.savedItems.length === 0}
									<p class="text-sm text-muted-foreground">No fields yet.</p>
								{/if}
								{#each controller.fields.savedItems as field (field.id)}
									{#if controller.editing.field === field.id}
										{@const draft = controller.fields.get(field.id)}
										{@const optionsId = `field-${field.id}-options`}
										<div class="grid gap-3 border-t py-3 first:border-t-0">
											<div class="grid max-w-md gap-1.5">
												<Label for={`field-${field.id}-name`}>Name</Label>
												<Input
													id={`field-${field.id}-name`}
													bind:value={draft.value.attributes.name}
												/>
											</div>
											<div class="grid gap-1.5">
												<Label for={optionsId}>Options</Label>
												<Input
													id={optionsId}
													aria-describedby={`${optionsId}-help`}
													value={controller.fieldOptionsText(draft.value)}
													oninput={(event) =>
														controller.setFieldOptionsText(
															field.id,
															event.currentTarget.value
														)}
												/>
												<p
													id={`${optionsId}-help`}
													class="text-xs text-muted-foreground"
												>
													Separate options with commas.
												</p>
											</div>
											{@render archiveField(
												`field-${field.id}`,
												draft.value.attributes
											)}
											<SettingsFormActions
												onSave={() =>
													controller.updateField(
														draft.value,
														controller.fieldOptionsText(draft.value)
													)}
												onCancel={() => controller.closeEditor("field")}
												dirty={draft.dirty ||
													controller.fieldOptionTextEdits.has(field.id)}
												pending={controller.saving}
												cancelRequiresChanges={false}
											/>
										</div>
									{:else}
										<div
											class="flex min-h-11 items-center gap-3 border-t py-2 first:border-t-0"
										>
											<div class="grid min-w-0 flex-1 gap-0.5">
												<span class="text-sm font-medium">
													{field.attributes.name}
												</span>
												<span class="text-xs text-muted-foreground">
													{controller.fieldOptionsText(field)}
												</span>
											</div>
											{#if field.attributes.archived}
												<Badge variant="outline">Archived</Badge>
											{/if}
											{@render editButton(field.attributes.name, () =>
												controller.edit("field", field.id)
											)}
										</div>
									{/if}
								{/each}
							</Card.Content>
						</Card.Root>
					</fieldset>
				{/snippet}
			</LoadingQueryWrapper>
		{:else}
			<p class="text-sm text-muted-foreground">
				Severities, types, roles, tags and fields are configured while incident management is on.
			</p>
		{/if}
	</div>
</PageCanvas>

{#snippet severityFields(idPrefix: string, fields: SeverityFields)}
	<div class="grid max-w-2xl grid-cols-1 gap-3 sm:grid-cols-[minmax(0,1fr)_6rem_6rem]">
		<div class="grid gap-1.5">
			<Label for={`${idPrefix}-name`}>Name</Label>
			<Input id={`${idPrefix}-name`} bind:value={fields.name} />
		</div>
		<div class="grid gap-1.5">
			<Label for={`${idPrefix}-rank`}>Rank</Label>
			<Input id={`${idPrefix}-rank`} type="number" bind:value={fields.rank} />
		</div>
		<div class="grid gap-1.5">
			<Label for={`${idPrefix}-color`}>Color</Label>
			<Input id={`${idPrefix}-color`} type="color" bind:value={fields.color} />
		</div>
	</div>
	<div class="grid max-w-2xl gap-1.5">
		<Label for={`${idPrefix}-description`}>Description</Label>
		<Textarea id={`${idPrefix}-description`} bind:value={fields.description} />
	</div>
{/snippet}

{#snippet roleFields(
	idPrefix: string,
	fields: { name: string; maxAssignees?: number | null },
	limitError: string | undefined
)}
	<div class="grid max-w-2xl grid-cols-1 gap-3 sm:grid-cols-[minmax(0,1fr)_8rem]">
		<div class="grid gap-1.5">
			<Label for={`${idPrefix}-name`}>Name</Label>
			<Input id={`${idPrefix}-name`} bind:value={fields.name} />
		</div>
		<div class="grid gap-1.5">
			<Label for={`${idPrefix}-limit`}>Limit</Label>
			<Input
				id={`${idPrefix}-limit`}
				type="number"
				aria-describedby={`${idPrefix}-limit-help`}
				aria-invalid={!!limitError}
				bind:value={() => fields.maxAssignees, (value) => (fields.maxAssignees = value ?? undefined)}
			/>
		</div>
	</div>
	<p id={`${idPrefix}-limit-help`} class="text-xs text-muted-foreground">
		How many people can hold this role in one incident. Leave empty for any number.
	</p>
	{#if limitError}
		<p class="text-xs text-destructive">{limitError}</p>
	{/if}
{/snippet}

{#snippet archiveField(idPrefix: string, fields: { archived: boolean })}
	<label class="flex items-center gap-2 text-sm">
		<Checkbox id={`${idPrefix}-archived`} bind:checked={fields.archived} />
		Archive
	</label>
{/snippet}

{#snippet severityRow(severity: IncidentSeverity)}
	<div class="flex min-h-11 items-center gap-3 border-t py-2 first:border-t-0">
		<div class="grid min-w-0 flex-1 gap-0.5">
			<div class="flex flex-wrap items-center gap-2">
				<StatusBadge status={incidentSeverityStatus(severity)} />
				{#if severity.attributes.archived}
					<Badge variant="outline">Archived</Badge>
				{/if}
			</div>
			{#if severity.attributes.description}
				<p class="text-sm text-muted-foreground">{severity.attributes.description}</p>
			{/if}
		</div>
		<span class="text-xs text-muted-foreground tabular-nums">Rank {severity.attributes.rank}</span>
		{@render editButton(severity.attributes.name, () => controller.edit("severity", severity.id))}
	</div>
{/snippet}

{#snippet editButton(name: string, onEdit: () => void)}
	{#if controller.canEdit}
		<Button size="sm" variant="ghost" aria-label={`Edit ${name}`} onclick={onEdit}>
			<RiPencilLine data-icon="inline-start" />
			Edit
		</Button>
	{/if}
{/snippet}
