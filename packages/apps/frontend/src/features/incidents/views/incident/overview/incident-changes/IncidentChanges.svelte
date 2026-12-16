<script lang="ts">
	import RiCloseLine from "remixicon-svelte/icons/close-line";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Button } from "$components/ui/button";
	import * as NativeSelect from "$components/ui/native-select";
	import * as Popover from "$components/ui/popover";
	import { Skeleton } from "$components/ui/skeleton";
	import { INCIDENT_CHANGE_ROLE_OPTIONS, type IncidentChangeRole } from "$features/incidents/lib/changes";
	import { initIncidentChangesController, type ChangeOption } from "./controller.svelte";

	const changes = initIncidentChangesController();
</script>

{#snippet optionList(
	options: ChangeOption[],
	loading: boolean,
	emptyMessage: string,
	onSelect: (id: string) => void
)}
	{#if loading}
		<Skeleton class="h-5 w-full" />
	{:else if options.length}
		<ul class="flex max-h-64 flex-col gap-1 overflow-y-auto">
			{#each options as option (option.id)}
				<li>
					<Button
						variant="ghost"
						size="sm"
						class="h-auto w-full flex-col items-start gap-0 py-1 text-left whitespace-normal"
						onclick={() => onSelect(option.id)}
					>
						<span>{option.label}</span>
						{#if option.occurredAt}
							<span class="text-xs font-normal text-muted-foreground">
								{#if option.environment}
									{option.environment} ·
								{/if}
								<Timestamp value={option.occurredAt} style="short" />
							</span>
						{/if}
					</Button>
				</li>
			{/each}
		</ul>
	{:else}
		<p class="text-sm text-muted-foreground">{emptyMessage}</p>
	{/if}
{/snippet}

{#snippet changeActions()}
	<Popover.Root bind:open={changes.linkingRuntimeChange}>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button {...props} variant="outline" size="sm">Link change</Button>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content class="flex w-80 flex-col gap-2" align="end">
			<p class="text-sm font-medium">Link a recent change as a candidate cause</p>
			{@render optionList(
				changes.runtimeChangeOptions,
				changes.runtimeChangesLoading,
				"No recent changes.",
				changes.linkRuntimeChange
			)}
		</Popover.Content>
	</Popover.Root>
	<Popover.Root bind:open={changes.planningFix}>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button {...props} variant="outline" size="sm">Plan a fix</Button>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content class="flex w-80 flex-col gap-2" align="end">
			<p class="text-sm font-medium">Link an open proposal as the planned fix</p>
			{@render optionList(
				changes.proposalOptions,
				changes.proposalsLoading,
				"No open proposals.",
				changes.planFix
			)}
		</Popover.Content>
	</Popover.Root>
{/snippet}

<section aria-labelledby="changes-title" class="flex flex-col gap-3">
	<SectionHeading
		id="changes-title"
		title="Changes"
		count={changes.rows.length || undefined}
		actions={changes.rows.length || changes.changesQuery.isLoadingError ? changeActions : undefined}
	/>
	<LoadingQueryWrapper query={changes.changesQuery} feedback="quiet">
		{#snippet loading()}
			<Skeleton class="h-5 w-1/2" />
		{/snippet}
		{#snippet error()}
			<span>Linked changes could not be loaded.</span>
		{/snippet}
		{#snippet view()}
			{#if changes.rows.length}
				<RowList label="Linked changes">
					{#each changes.rows as change (change.id)}
						<li class="flex min-h-[52px] flex-wrap items-center gap-3 px-4 py-2.5">
							<div class="flex min-w-0 flex-1 flex-col gap-0.5">
								{#if change.href}
									<a
										class="type-title wrap-anywhere hover:underline"
										href={change.href}
										target="_blank"
										rel="noreferrer"
									>
										{change.label}
									</a>
								{:else}
									<span class="type-title wrap-anywhere">{change.label}</span>
								{/if}
								<span class="text-xs text-muted-foreground">{change.roleLabel}</span>
								{#if change.note}
									<span class="text-sm text-muted-foreground">{change.note}</span>
								{/if}
							</div>
							<NativeSelect.Root
								aria-label="Role of {change.label}"
								size="sm"
								value={change.role}
								disabled={changes.changePending}
								onchange={(event) =>
									changes.setRole(
										change.id,
										event.currentTarget.value as IncidentChangeRole
									)}
							>
								{#each INCIDENT_CHANGE_ROLE_OPTIONS as option (option.value)}
									<NativeSelect.Option value={option.value}>
										{option.label}
									</NativeSelect.Option>
								{/each}
							</NativeSelect.Root>
							<Button
								variant="ghost"
								size="icon-sm"
								aria-label="Unlink {change.label}"
								disabled={changes.changePending}
								onclick={() => changes.removeChange(change.id)}
							>
								<RiCloseLine />
							</Button>
						</li>
					{/each}
				</RowList>
			{:else}
				<Panel>
					<EmptyState variant="line" message="No changes linked." actions={changeActions} />
				</Panel>
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
</section>
