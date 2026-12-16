<script lang="ts">
	import RiCloseLine from "remixicon-svelte/icons/close-line";
	import RiPencilLine from "remixicon-svelte/icons/pencil-line";
	import { resolve } from "$app/paths";
	import * as Avatar from "$components/ui/avatar";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import { Skeleton } from "$components/ui/skeleton";
	import * as Tooltip from "$components/ui/tooltip";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import ContextLink from "$components/common/context-link/ContextLink.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import EntityAvatar from "$components/common/entity-avatar/EntityAvatar.svelte";
	import MemberPicker from "$components/common/member-picker/MemberPicker.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { useIncidentResponse } from "../response.svelte";
	import { useIncidentOverviewController } from "./controller.svelte";

	const overview = useIncidentOverviewController();
	const response = useIncidentResponse();
	const review = $derived(overview.review);
</script>

<ContextGroup id="incident-details-title" title="Details">
	<FactList>
		{#each overview.facts as fact (fact.key)}
			{#if fact.kind === "status"}
				<Fact label={fact.label}>
					<StatusBadge status={fact.status} />
				</Fact>
			{:else if fact.kind === "time" && fact.value}
				<Fact label={fact.label}>
					<Timestamp value={fact.value} style="short" />
				</Fact>
			{:else if fact.kind === "time"}
				<Fact label={fact.label} fallback={fact.fallback} />
			{:else}
				<Fact label={fact.label} value={fact.text} />
			{/if}
		{/each}
	</FactList>
	{#if overview.tags.length}
		<ul class="flex flex-wrap gap-1.5" aria-label="Tags">
			{#each overview.tags as tag (tag.id)}
				<li><Badge variant="neutral">{tag.label}</Badge></li>
			{/each}
		</ul>
	{/if}
</ContextGroup>

<ContextGroup id="review-title" title="Retrospective">
	{#if review.kind === "loading"}
		<Skeleton class="h-5 w-24" />
		<Skeleton class="h-4 w-full" />
	{:else if review.kind === "error"}
		<div role="alert" class="flex flex-wrap items-center gap-3 text-sm">
			<span>Review status could not be loaded.</span>
			<Button variant="outline" size="sm" onclick={review.retry}>Retry</Button>
		</div>
	{:else}
		<div class="flex items-center justify-between gap-3">
			<StatusBadge status={review.status} />
			{#if review.reportHref}
				<Button
					size="sm"
					variant={review.primaryAction ? "default" : "outline"}
					href={review.reportHref}
				>
					Open report
				</Button>
			{/if}
		</div>
		<p class="text-sm text-muted-foreground">{review.explanation}</p>
		{#if review.ownerName}
			<p class="text-xs text-muted-foreground">Owner: {review.ownerName}</p>
		{/if}
	{/if}
</ContextGroup>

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
		<p class="text-sm text-muted-foreground">
			No roles configured
			{#if response.canConfigureRoles}
				·
				<a class="underline underline-offset-4" href={resolve("/settings/incidents")}>
					Add them in settings
				</a>
			{/if}
		</p>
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

{#if overview.ticket}
	<ContextGroup id="links-title" title="Links">
		<ContextLink href={overview.ticket.url} title={overview.ticket.label} external />
	</ContextGroup>
{/if}

{#snippet recordMilestone()}
	{#if response.canManage}
		<Button variant="link" size="inline" class="text-xs" onclick={response.openRecordMilestone}>
			Record milestone
		</Button>
	{/if}
{/snippet}

<ContextGroup id="milestones-title" title="Timeline" actions={recordMilestone}>
	{#if overview.milestones.length}
		<ol aria-label="Incident milestones" class="flex flex-col">
			{#each overview.milestones as entry (entry.id)}
				<li
					class="group relative grid grid-cols-[12px_minmax(0,1fr)_auto] gap-x-3 pb-5 before:absolute before:top-4 before:bottom-0 before:left-[5.5px] before:w-px before:bg-border last:pb-0 last:before:hidden"
				>
					<span
						class="mt-1.5 size-2 justify-self-center rounded-full {entry.marker}"
						aria-hidden="true"
					></span>
					<div class="flex min-w-0 flex-col gap-0.5">
						<span class="flex flex-wrap items-baseline gap-x-2 text-sm font-medium">
							{entry.label}
							{#if entry.caption}
								<span class="text-xs font-normal text-muted-foreground">{entry.caption}</span>
							{/if}
						</span>
						<Timestamp
							value={entry.at}
							style="short"
							class="self-start text-xs text-muted-foreground"
						/>
						{#if entry.description}
							<p class="text-sm whitespace-pre-wrap text-muted-foreground">
								{entry.description}
							</p>
						{/if}
						{#if entry.meta}
							<span class="text-xs text-muted-foreground">{entry.meta}</span>
						{/if}
					</div>
					{#if response.canManage}
						<Button
							variant="ghost"
							size="icon-sm"
							class="opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
							aria-label="Edit {entry.label} milestone"
							onclick={() => response.openEditMilestone(entry.milestone)}
						>
							<RiPencilLine />
						</Button>
					{/if}
				</li>
			{/each}
		</ol>
	{:else}
		<p class="text-sm text-muted-foreground">No milestones recorded.</p>
	{/if}
</ContextGroup>
