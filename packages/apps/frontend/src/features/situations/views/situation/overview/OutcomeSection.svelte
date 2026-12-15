<script lang="ts">
	import ErrorAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { Button } from "$components/ui/button";
	import { Checkbox } from "$components/ui/checkbox";
	import * as Dialog from "$components/ui/dialog";
	import { Input } from "$components/ui/input";
	import { Label } from "$components/ui/label";
	import * as NativeSelect from "$components/ui/native-select";
	import { Skeleton } from "$components/ui/skeleton";
	import { Spinner } from "$components/ui/spinner";
	import { Textarea } from "$components/ui/textarea";
	import { ACTION_KIND_OPTIONS, STATED_VERDICT_OPTIONS } from "$features/situations/lib/outcomes";

	import { useSituationController } from "../controller.svelte";
	import type { SituationOutcomesController } from "./situationOutcomes.svelte";

	type Props = { outcomes: SituationOutcomesController };
	const { outcomes }: Props = $props();

	const situation = useSituationController();

	const panel = $derived(outcomes.panel);
	const actionDraft = $derived(outcomes.actionDraft);
	const outcomeDraft = $derived(outcomes.outcomeDraft);
</script>

{#snippet headingActions()}
	{#if outcomes.canRecord}
		<Button variant="outline" size="sm" onclick={outcomes.openActionDialog}>Record action</Button>
	{/if}
	{#if panel.canState}
		<Button
			variant={situation.stateOutcomePrimary ? "default" : "outline"}
			size="sm"
			onclick={outcomes.openOutcomeDialog}
		>
			State outcome
		</Button>
	{/if}
{/snippet}

{#snippet recovery()}
	{#if panel.rows.length > 0}
		<ul aria-label="Recovery" class="flex flex-col gap-3">
			{#each panel.rows as row (row.id)}
				<li class="flex flex-col gap-1">
					<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
						<StatusBadge status={row.recovery} />
						<span class="text-sm">{row.sourceLine}</span>
					</div>
					{#if row.summary}
						<p class="text-sm text-muted-foreground wrap-anywhere">{row.summary}</p>
					{/if}
					{#if row.evaluatedAt}
						<p class="text-xs text-muted-foreground">
							{#if row.source === "measured"}
								<span>Measured</span>
							{:else}
								<span>Stated</span>
							{/if}
							<Timestamp value={row.evaluatedAt} />
						</p>
					{/if}
				</li>
			{/each}
		</ul>
	{:else if panel.pendingLine}
		<p class="text-sm text-muted-foreground">{panel.pendingLine}</p>
	{/if}
{/snippet}

{#snippet actionList()}
	{#if outcomes.actionRows.length > 0}
		<ul aria-label="Actions" class="flex flex-col gap-3">
			{#each outcomes.actionRows as action (action.id)}
				<li class="flex flex-col gap-1">
					<div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
						<span class="text-sm font-medium wrap-anywhere">{action.title}</span>
						{#if action.canMarkRemedial}
							<Button
								variant="link"
								size="inline"
								class="text-xs"
								disabled={outcomes.markPending}
								onclick={() => outcomes.markRemedial(action.id)}
							>
								Mark as a fix
							</Button>
						{/if}
					</div>
					<p class="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
						<span>{action.kind}</span>
						<span aria-hidden="true">·</span>
						<span>{action.source}</span>
						<span aria-hidden="true">·</span>
						<Timestamp value={action.occurredAt} />
						{#if action.remedial}
							<span aria-hidden="true">·</span>
							<span>{action.remedial}</span>
						{/if}
						{#each action.subjects as subject (subject)}
							<span aria-hidden="true">·</span>
							<span>{subject}</span>
						{/each}
					</p>
				</li>
			{/each}
		</ul>
	{:else}
		<p class="text-sm text-muted-foreground">No actions have been recorded.</p>
	{/if}
{/snippet}

<section aria-labelledby="outcome-title" class="flex flex-col gap-3">
	<SectionHeading id="outcome-title" title="Actions and recovery" actions={headingActions} />

	{#if outcomes.loading}
		<div class="flex flex-col gap-2" aria-label="Loading actions and recovery">
			<Skeleton class="h-5 w-1/2" />
			<Skeleton class="h-5 w-2/3" />
		</div>
	{:else if outcomes.loadFailed}
		<div role="alert" class="flex flex-col items-start gap-2 text-sm">
			<p>Actions and recovery could not be loaded.</p>
			<Button variant="outline" size="sm" onclick={outcomes.retry}>Retry</Button>
		</div>
	{:else}
		{@render recovery()}
		{@render actionList()}
	{/if}
</section>

<Dialog.Root
	open={!!actionDraft}
	onOpenChange={(open) => {
		if (!open) {
			outcomes.closeActionDialog();
		}
	}}
>
	<Dialog.Content class="sm:max-w-[480px]">
		{#if actionDraft}
			<form
				class="flex flex-col gap-4"
				onsubmit={(event) => {
					event.preventDefault();
					outcomes.submitAction();
				}}
			>
				<Dialog.Header>
					<Dialog.Title>Record action</Dialog.Title>
					<Dialog.Description>Record something a responder did.</Dialog.Description>
				</Dialog.Header>
				<div class="flex flex-col gap-2">
					<Label for="situation-action-title">What was done</Label>
					<Input
						id="situation-action-title"
						maxlength={150}
						required
						bind:value={actionDraft.title}
					/>
				</div>
				<div class="grid gap-4 sm:grid-cols-2">
					<div class="flex flex-col gap-2">
						<Label for="situation-action-kind">Kind</Label>
						<NativeSelect.Root id="situation-action-kind" bind:value={actionDraft.kind}>
							{#each ACTION_KIND_OPTIONS as option (option.value)}
								<NativeSelect.Option value={option.value}>{option.label}</NativeSelect.Option>
							{/each}
						</NativeSelect.Root>
					</div>
					<div class="flex flex-col gap-2">
						<Label for="situation-action-time">When</Label>
						<Input
							id="situation-action-time"
							type="datetime-local"
							required
							bind:value={actionDraft.time}
						/>
					</div>
				</div>
				<div class="flex flex-col gap-2">
					<Label for="situation-action-body">Details</Label>
					<Textarea
						id="situation-action-body"
						rows={3}
						placeholder="Optional"
						bind:value={actionDraft.body}
					/>
				</div>
				<div class="flex items-center gap-2">
					<Checkbox id="situation-action-remedial" bind:checked={actionDraft.remedial} />
					<Label for="situation-action-remedial">This was a fix for the situation</Label>
				</div>
				<ErrorAlert error={outcomes.actionError} dismissable={false} />
				<Dialog.Footer>
					<Button type="button" variant="ghost" onclick={outcomes.closeActionDialog}>Cancel</Button>
					<Button type="submit" disabled={outcomes.recordPending}>
						{#if outcomes.recordPending}
							<Spinner data-icon="inline-start" />
						{/if}
						Record
					</Button>
				</Dialog.Footer>
			</form>
		{/if}
	</Dialog.Content>
</Dialog.Root>

<Dialog.Root
	open={!!outcomeDraft}
	onOpenChange={(open) => {
		if (!open) {
			outcomes.closeOutcomeDialog();
		}
	}}
>
	<Dialog.Content class="sm:max-w-[480px]">
		{#if outcomeDraft}
			<form
				class="flex flex-col gap-4"
				onsubmit={(event) => {
					event.preventDefault();
					outcomes.submitOutcome();
				}}
			>
				<Dialog.Header>
					<Dialog.Title>State outcome</Dialog.Title>
					<Dialog.Description>No watch measures this situation's recovery.</Dialog.Description>
				</Dialog.Header>
				<div class="flex flex-col gap-2">
					<Label for="situation-outcome-verdict">Recovery</Label>
					<NativeSelect.Root id="situation-outcome-verdict" bind:value={outcomeDraft.verdict}>
						{#each STATED_VERDICT_OPTIONS as option (option.value)}
							<NativeSelect.Option value={option.value}>{option.label}</NativeSelect.Option>
						{/each}
					</NativeSelect.Root>
				</div>
				<div class="flex flex-col gap-2">
					<Label for="situation-outcome-summary">Summary</Label>
					<Textarea
						id="situation-outcome-summary"
						rows={3}
						placeholder="Optional"
						bind:value={outcomeDraft.summary}
					/>
				</div>
				<ErrorAlert error={outcomes.outcomeError} dismissable={false} />
				<Dialog.Footer>
					<Button type="button" variant="ghost" onclick={outcomes.closeOutcomeDialog}>
						Cancel
					</Button>
					<Button type="submit" disabled={outcomes.statePending}>
						{#if outcomes.statePending}
							<Spinner data-icon="inline-start" />
						{/if}
						Save
					</Button>
				</Dialog.Footer>
			</form>
		{/if}
	</Dialog.Content>
</Dialog.Root>
