<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";
	import RiCloseLine from "remixicon-svelte/icons/close-line";
	import RiSearchEyeLine from "remixicon-svelte/icons/search-eye-line";
	import { resolve } from "$app/paths";
	import * as Avatar from "$components/ui/avatar";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import * as Popover from "$components/ui/popover";
	import { Skeleton } from "$components/ui/skeleton";
	import * as Tooltip from "$components/ui/tooltip";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import ContextLink from "$components/common/context-link/ContextLink.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import EntityAvatar from "$components/common/entity-avatar/EntityAvatar.svelte";
	import MemberPicker from "$components/common/member-picker/MemberPicker.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import SituationCombobox from "$features/situations/components/situation-combobox/SituationCombobox.svelte";
	import { useIncidentResponse } from "../response.svelte";
	import { useIncidentOverviewController, type LinkedSituationView } from "./controller.svelte";

	const overview = useIncidentOverviewController();
	const response = useIncidentResponse();
</script>

<ContextGroup id="incident-details-title" title="Details">
	<FactList>
		{#each overview.facts as fact (fact.key)}
			{#if fact.kind === "status"}
				<Fact label={fact.label}>
					<StatusBadge status={fact.status} />
				</Fact>
			{:else}
				<Fact label={fact.label} value={fact.text} />
			{/if}
		{/each}
		{#if overview.openedAt}
			<Fact label="Opened">
				<Timestamp value={overview.openedAt} style="short" />
			</Fact>
		{/if}
		{#if overview.resolvedAt}
			<Fact label="Resolved">
				<Timestamp value={overview.resolvedAt} style="short" />
			</Fact>
		{/if}
	</FactList>
	{#if overview.tags.length}
		<ul class="flex flex-wrap gap-1.5" aria-label="Tags">
			{#each overview.tags as tag (tag.id)}
				<li><Badge variant="neutral">{tag.label}</Badge></li>
			{/each}
		</ul>
	{/if}
</ContextGroup>

{#snippet configureRoles()}
	<a class="text-xs underline underline-offset-4" href={resolve("/settings/incidents")}>Add in settings</a>
{/snippet}

<ContextGroup id="roles-title" title="Roles">
	{#if response.hasRoles}
		{#each response.roleGroups as group (group.roleId)}
			{@const holderIds = group.holders.map((holder) => holder.userId)}
			<div class="flex flex-col gap-2">
				<div class="flex items-center justify-between gap-2">
					<span class="text-sm font-medium">
						{group.name}
						<span class="font-normal text-muted-foreground tabular-nums">{group.countLabel}</span>
						{#if group.archived}
							<span class="font-normal text-muted-foreground">· archived</span>
						{/if}
					</span>
					{#if response.canManage && !group.archived}
						{#if group.full}
							<Tooltip.Root>
								<Tooltip.Trigger>
									{#snippet child({ props })}
										<span {...props}>
											<Button variant="link" size="inline" disabled>Assign</Button>
										</span>
									{/snippet}
								</Tooltip.Trigger>
								<Tooltip.Content class="max-w-64">{group.fullReason}</Tooltip.Content>
							</Tooltip.Root>
						{:else}
							<MemberPicker
								excludeIds={holderIds}
								onSelect={(user) => response.assignRole(group.roleId, user.id)}
							>
								{#snippet trigger(props)}
									<Button {...props} variant="link" size="inline">Assign</Button>
								{/snippet}
							</MemberPicker>
						{/if}
					{/if}
				</div>
				{#if group.holders.length}
					<ul class="flex flex-col gap-2">
						{#each group.holders as holder (holder.assignmentId)}
							<li class="group flex items-center gap-3">
								<Avatar.Root class="size-7 shrink-0 [&_svg]:size-7!" loadingStatus="loaded">
									<EntityAvatar kind="user" id={holder.userId} size={28} />
								</Avatar.Root>
								<span class="min-w-0 flex-1 truncate text-sm">{holder.name}</span>
								{#if response.canManage}
									<Button
										variant="ghost"
										size="icon-sm"
										class="opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
										aria-label="Remove {holder.name} as {group.name}"
										onclick={() => response.unassignRole(holder.assignmentId)}
									>
										<RiCloseLine />
									</Button>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</div>
		{/each}
	{:else}
		<EmptyState
			variant="line"
			message="No roles configured"
			actions={response.canConfigureRoles ? configureRoles : undefined}
		/>
	{/if}
</ContextGroup>

{#if overview.teams.length}
	<ContextGroup id="teams-title" title="Teams">
		<ul class="flex flex-col gap-1.5 text-sm font-medium">
			{#each overview.teams as team (team.id)}
				<li>{team.name}</li>
			{/each}
		</ul>
	</ContextGroup>
{/if}

{#snippet linkSituationAction()}
	<SituationCombobox linkedIds={response.linkedSituationIds} onSelect={response.linkSituation}>
		{#snippet trigger(props)}
			<Button {...props} variant="link" size="inline" class="text-xs">
				<RiAddLine />
				Link
			</Button>
		{/snippet}
	</SituationCombobox>
{/snippet}

{#snippet unlinkSituation(situation: LinkedSituationView)}
	<Popover.Root>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button {...props} variant="ghost" size="icon-sm" aria-label="Unlink {situation.title}">
					<RiCloseLine />
				</Button>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content class="flex w-64 flex-col gap-3" align="end">
			<p class="text-sm">Unlink this situation? It will be re-evaluated and may close.</p>
			<Button
				size="sm"
				variant="outline"
				class="self-end"
				onclick={() => response.unlinkSituation(situation.id)}
			>
				Unlink
			</Button>
		</Popover.Content>
	</Popover.Root>
{/snippet}

<ContextGroup id="situations-title" title="Situations" actions={linkSituationAction}>
	{#if overview.situations.length}
		<ul class="flex flex-col gap-1">
			{#each overview.situations as situation (situation.id)}
				<li>
					<ContextLink
						href={situation.href}
						reference={situation.reference}
						title={situation.title}
					/>
					<div class="flex items-center gap-1">
						<div
							class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground"
						>
							<StatusBadge status={situation.status} variant="inline" />
							{#if situation.createdForIncident}
								<span>Created for this incident</span>
							{/if}
						</div>
						{#if situation.investigationHref}
							<Button
								variant="ghost"
								size="icon-sm"
								href={situation.investigationHref}
								aria-label="Open the investigation of {situation.title}"
								title="Open investigation"
							>
								<RiSearchEyeLine />
							</Button>
						{/if}
						{@render unlinkSituation(situation)}
					</div>
				</li>
			{/each}
		</ul>
	{:else}
		<EmptyState variant="line" message="No situations are linked." />
	{/if}
</ContextGroup>

{#if overview.review}
	<ContextGroup id="review-title" title="Retrospective">
		{#if overview.review.kind === "pending"}
			<p class="text-sm text-muted-foreground">Starts when the incident is resolved.</p>
		{:else}
			{@const review = overview.review}
			<LoadingQueryWrapper query={overview.retrospectiveQuery} feedback="quiet">
				{#snippet loading()}
					<Skeleton class="h-5 w-24" />
					<Skeleton class="h-4 w-full" />
				{/snippet}
				{#snippet error()}
					<span>Review status could not be loaded.</span>
				{/snippet}
				{#snippet view()}
					<div class="flex items-center justify-between gap-3">
						<StatusBadge status={review.status} />
						<Button
							size="sm"
							variant={review.primaryAction ? "default" : "outline"}
							href={review.reportHref}
						>
							Open report
						</Button>
					</div>
					<p class="text-sm text-muted-foreground">{review.explanation}</p>
					{#if review.ownerName}
						<p class="text-xs text-muted-foreground">Owner: {review.ownerName}</p>
					{/if}
				{/snippet}
			</LoadingQueryWrapper>
		{/if}
	</ContextGroup>
{/if}

{#if overview.links.length}
	<ContextGroup id="links-title" title="Links">
		{#each overview.links as link (link.key)}
			<ContextLink href={link.url} title={link.label} external />
		{/each}
	</ContextGroup>
{/if}
