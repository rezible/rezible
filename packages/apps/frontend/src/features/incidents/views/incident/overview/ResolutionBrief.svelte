<script lang="ts">
	import { formatProseTimes } from "$lib/time";
	import RiCloseLine from "remixicon-svelte/icons/close-line";

	import ErrorAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import ListRow from "$components/common/list-row/ListRow.svelte";
	import ListRowFact from "$components/common/list-row-fact/ListRowFact.svelte";
	import Panel from "$components/common/panel/Panel.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { Button } from "$components/ui/button";
	import * as Dialog from "$components/ui/dialog";
	import { Input } from "$components/ui/input";
	import { Label } from "$components/ui/label";
	import * as NativeSelect from "$components/ui/native-select";
	import * as Popover from "$components/ui/popover";
	import { Skeleton } from "$components/ui/skeleton";
	import { Spinner } from "$components/ui/spinner";
	import { Textarea } from "$components/ui/textarea";
	import WatchDetail from "$features/services/components/watch-detail/WatchDetail.svelte";
	import { ACTION_KIND_OPTIONS } from "$features/situations/lib/outcomes";
	import { INCIDENT_CHANGE_ROLE_OPTIONS, type IncidentChangeRole } from "$features/incidents/lib/brief";

	import { IncidentBriefController } from "./brief.svelte";

	const brief = new IncidentBriefController();
	const actionDraft = $derived(brief.actionDraft);
</script>

{#snippet changeActions()}
	<Popover.Root bind:open={brief.planningFix}>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button {...props} variant="outline" size="sm">Plan a fix</Button>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content class="flex w-80 flex-col gap-2" align="end">
			<p class="text-sm font-medium">Link an open proposal as the planned fix</p>
			{#if brief.proposalsLoading}
				<Skeleton class="h-5 w-full" />
			{:else if brief.proposals.length}
				<ul class="flex max-h-64 flex-col gap-1 overflow-y-auto">
					{#each brief.proposals as proposal (proposal.id)}
						<li>
							<Button
								variant="ghost"
								size="sm"
								class="h-auto w-full justify-start py-1 text-left whitespace-normal"
								onclick={() => brief.planFix(proposal.id)}
							>
								#{proposal.attributes.number}
								{proposal.attributes.title}
							</Button>
						</li>
					{/each}
				</ul>
			{:else}
				<p class="text-sm text-muted-foreground">No open proposals.</p>
			{/if}
		</Popover.Content>
	</Popover.Root>
{/snippet}

{#snippet watchToggle(watchId: string)}
	<Button
		variant="link"
		size="inline"
		class="self-start text-xs"
		aria-expanded={brief.openWatchId === watchId}
		onclick={() => brief.toggleWatch(watchId)}
	>
		{brief.openWatchId === watchId ? "Hide watch" : "Show watch"}
	</Button>
	{#if brief.openWatchId === watchId}
		{#if brief.openWatchLoading}
			<Skeleton class="h-16 w-full" />
		{:else if brief.openWatchFailed}
			<p role="alert" class="text-sm text-muted-foreground">The watch could not be loaded.</p>
		{:else if brief.openWatch}
			<Panel padding="none" class="p-3">
				<WatchDetail detail={brief.openWatch} />
			</Panel>
		{/if}
	{/if}
{/snippet}

{#snippet actionActions()}
	<Button variant="outline" size="sm" onclick={brief.openActionDialog}>Record action</Button>
{/snippet}

{#if brief.briefQuery.isPending}
	<div class="flex flex-col gap-2" aria-label="Loading resolution brief">
		<Skeleton class="h-5 w-1/2" />
		<Skeleton class="h-5 w-2/3" />
	</div>
{:else if brief.briefQuery.isError}
	<div role="alert" class="flex flex-col items-start gap-2 text-sm">
		<p>The resolution brief could not be loaded.</p>
		<Button variant="outline" size="sm" onclick={brief.retry}>Retry</Button>
	</div>
{:else}
	<section aria-labelledby="next-checks-title" class="flex flex-col gap-3">
		<SectionHeading id="next-checks-title" title="Next checks" count={brief.nextChecks.length} />
		{#if brief.nextChecks.length}
			<RowList ordered label="Next checks">
				{#each brief.nextChecks as check, index (index)}
					<li class="flex min-h-[52px] items-baseline gap-3 px-4 py-3 text-sm">
						<span class="w-4 shrink-0 text-muted-foreground tabular-nums">{index + 1}</span>
						<span class="min-w-0 wrap-anywhere">{formatProseTimes(check)}</span>
					</li>
				{/each}
			</RowList>
		{:else}
			<Panel>
				<EmptyState variant="line" message="Nothing left to check." />
			</Panel>
		{/if}
	</section>

	<section aria-labelledby="changes-title" class="flex flex-col gap-3">
		<SectionHeading
			id="changes-title"
			title="Changes"
			count={brief.changes.length}
			actions={changeActions}
		/>
		{#if brief.changes.length}
			<RowList label="Linked changes">
				{#each brief.changes as change (change.id)}
					<li class="flex min-h-[60px] flex-wrap items-center gap-3 px-4 py-3">
						<div class="flex min-w-0 flex-1 flex-col gap-1">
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
						</div>
						<NativeSelect.Root
							aria-label="Role of {change.label}"
							size="sm"
							value={change.role}
							disabled={brief.changePending}
							onchange={(event) =>
								brief.setRole(change.id, event.currentTarget.value as IncidentChangeRole)}
						>
							{#each INCIDENT_CHANGE_ROLE_OPTIONS as option (option.value)}
								<NativeSelect.Option value={option.value}>{option.label}</NativeSelect.Option>
							{/each}
						</NativeSelect.Root>
						<Button
							variant="ghost"
							size="icon-sm"
							aria-label="Unlink {change.label}"
							disabled={brief.changePending}
							onclick={() => brief.removeChange(change.id)}
						>
							<RiCloseLine />
						</Button>
					</li>
				{/each}
			</RowList>
		{:else}
			<Panel>
				<EmptyState variant="line" message="No changes are linked to this incident." />
			</Panel>
		{/if}
		{#if brief.deploymentCandidates.length}
			<RowList label="Deployments around a linked situation">
				{#each brief.deploymentCandidates as candidate (candidate.changePointId)}
					<li class="flex min-h-[60px] flex-wrap items-center gap-3 px-4 py-3">
						<div class="flex min-w-0 flex-1 flex-col gap-1">
							<span class="type-title wrap-anywhere">{candidate.label}</span>
							<span class="text-xs text-muted-foreground">
								{candidate.situationTitle} · deployed {candidate.timing}
							</span>
						</div>
						<Button
							variant="outline"
							size="sm"
							disabled={brief.changePending}
							onclick={() => brief.linkDeployment(candidate.changePointId)}
						>
							Link as candidate
						</Button>
					</li>
				{/each}
			</RowList>
		{/if}
	</section>

	{#if brief.pullRequests.length}
		<section aria-labelledby="shipped-title" class="flex flex-col gap-3">
			<SectionHeading
				id="shipped-title"
				title="Shipped pull requests"
				count={brief.pullRequests.length}
			/>
			<RowList label="Shipped pull requests">
				{#each brief.pullRequests as pullRequest (pullRequest.id)}
					<li class="flex min-h-[60px] flex-col justify-center gap-1 px-4 py-3">
						{#if pullRequest.href}
							<a
								class="type-title wrap-anywhere hover:underline"
								href={pullRequest.href}
								target="_blank"
								rel="noreferrer"
							>
								{pullRequest.label}
							</a>
						{:else}
							<span class="type-title wrap-anywhere">{pullRequest.label}</span>
						{/if}
						{#if pullRequest.files.length}
							<span class="font-mono text-xs text-muted-foreground wrap-anywhere">
								{pullRequest.files.join(", ")}
								{#if pullRequest.moreFiles}
									and {pullRequest.moreFiles} more
								{/if}
							</span>
						{/if}
					</li>
				{/each}
			</RowList>
		</section>
	{/if}

	{#if brief.recovery.length || brief.watches.length}
		<section aria-labelledby="recovery-title" class="flex flex-col gap-3">
			<SectionHeading id="recovery-title" title="Recovery" />
			<RowList label="Recovery">
				{#each brief.watches as watch (watch.id)}
					<li class="flex min-h-[60px] flex-col justify-center gap-1 px-4 py-3">
						<span class="type-title">Watch · {watch.status}</span>
						<span class="text-xs text-muted-foreground">{watch.situationTitle}</span>
						{@render watchToggle(watch.id)}
					</li>
				{/each}
				{#each brief.recovery as row (row.id)}
					<li class="flex min-h-[60px] flex-col justify-center gap-1 px-4 py-3">
						<div class="flex flex-wrap items-center gap-2">
							<StatusBadge status={row.status} />
						</div>
						{#if row.summary}
							<p class="text-sm wrap-anywhere">{row.summary}</p>
						{/if}
						<p class="text-xs text-muted-foreground">{row.source} · {row.situationTitle}</p>
						{#if row.watchId}
							{@render watchToggle(row.watchId)}
						{/if}
					</li>
				{/each}
			</RowList>
		</section>
	{/if}

	{#if brief.learnings.length}
		<section aria-labelledby="learnings-title" class="flex flex-col gap-3">
			<SectionHeading id="learnings-title" title="Learnings" count={brief.learnings.length} />
			<RowList label="Learnings">
				{#each brief.learnings as learning (learning.id)}
					<li class="px-4 py-3 text-sm wrap-anywhere">{learning.body}</li>
				{/each}
			</RowList>
			{#if brief.learningsCut}
				<p class="text-xs text-muted-foreground">More learnings apply than are listed.</p>
			{/if}
		</section>
	{/if}

	<section aria-labelledby="incident-actions-title" class="flex flex-col gap-3">
		<SectionHeading
			id="incident-actions-title"
			title="Actions"
			count={brief.actions.length}
			actions={actionActions}
		/>
		{#if brief.actions.length}
			<RowList label="Actions">
				{#each brief.actions as action (action.id)}
					{#snippet facts()}
						<ListRowFact>{action.kind}</ListRowFact>
						<ListRowFact>{action.source}</ListRowFact>
						<ListRowFact>
							<Timestamp value={action.occurredAt} style="short" />
						</ListRowFact>
						{#if action.remedial}
							<ListRowFact>{action.remedial}</ListRowFact>
						{/if}
					{/snippet}
					<ListRow title={action.title} {facts} />
				{/each}
			</RowList>
		{:else}
			<Panel>
				<EmptyState variant="line" message="No actions have been recorded." />
			</Panel>
		{/if}
	</section>
{/if}

<Dialog.Root
	open={!!actionDraft}
	onOpenChange={(open) => {
		if (!open) {
			brief.closeActionDialog();
		}
	}}
>
	<Dialog.Content class="sm:max-w-[480px]">
		{#if actionDraft}
			<form
				class="flex flex-col gap-4"
				onsubmit={(event) => {
					event.preventDefault();
					brief.submitAction();
				}}
			>
				<Dialog.Header>
					<Dialog.Title>Record action</Dialog.Title>
					<Dialog.Description>
						Record something a responder did during the incident. To credit an action with a
						situation's recovery, record it on that situation.
					</Dialog.Description>
				</Dialog.Header>
				<div class="flex flex-col gap-2">
					<Label for="incident-action-title">What was done</Label>
					<Input
						id="incident-action-title"
						maxlength={150}
						required
						bind:value={actionDraft.title}
					/>
				</div>
				<div class="grid gap-4 sm:grid-cols-2">
					<div class="flex flex-col gap-2">
						<Label for="incident-action-kind">Kind</Label>
						<NativeSelect.Root id="incident-action-kind" bind:value={actionDraft.kind}>
							{#each ACTION_KIND_OPTIONS as option (option.value)}
								<NativeSelect.Option value={option.value}>{option.label}</NativeSelect.Option>
							{/each}
						</NativeSelect.Root>
					</div>
					<div class="flex flex-col gap-2">
						<Label for="incident-action-time">When</Label>
						<Input
							id="incident-action-time"
							type="datetime-local"
							required
							bind:value={actionDraft.time}
						/>
					</div>
				</div>
				<div class="flex flex-col gap-2">
					<Label for="incident-action-body">Details</Label>
					<Textarea
						id="incident-action-body"
						rows={3}
						placeholder="Optional"
						bind:value={actionDraft.body}
					/>
				</div>
				<ErrorAlert error={brief.actionError} dismissable={false} />
				<Dialog.Footer>
					<Button type="button" variant="ghost" onclick={brief.closeActionDialog}>Cancel</Button>
					<Button type="submit" disabled={brief.recordPending}>
						{#if brief.recordPending}
							<Spinner data-icon="inline-start" />
						{/if}
						Record
					</Button>
				</Dialog.Footer>
			</form>
		{/if}
	</Dialog.Content>
</Dialog.Root>
