<script lang="ts">
	import { Button } from "$components/ui/button";
	import * as DropdownMenu from "$components/ui/dropdown-menu";
	import { Spinner } from "$components/ui/spinner";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import RiMoreLine from "remixicon-svelte/icons/more-line";
	import { declareIncidentHref } from "$features/situations/lib/routes";
	import type { SituationController } from "./controller.svelte";
	import type { SituationLifecycleController } from "./lifecycle.svelte";
	import type { InvestigationRunController } from "./investigation-run.svelte";

	type Props = {
		situation: SituationController;
		lifecycle: SituationLifecycleController;
		run: InvestigationRunController;
	};
	const { situation, lifecycle, run }: Props = $props();

	const actions = $derived(lifecycle.actions);
	const pending = $derived(lifecycle.actionPending);
	const hasMoreActions = $derived(actions.mute || actions.merge || actions.keepOpen || actions.close);
</script>

{#if actions.raise}
	<Button size="sm" disabled={pending} onclick={lifecycle.raise}>
		{#if lifecycle.raiseMutation.isPending}
			<Spinner data-icon="inline-start" />
		{/if}
		Raise
	</Button>
{/if}
{#if actions.startInvestigation}
	<Button
		size="sm"
		variant={actions.raise ? "outline" : "default"}
		disabled={pending || !!run.budgetMessage}
		onclick={lifecycle.startInvestigation}
	>
		{#if lifecycle.startInvestigationMutation.isPending}
			<Spinner data-icon="inline-start" />
		{/if}
		Start investigation
	</Button>
{/if}
{#if actions.unmute}
	<Button size="sm" variant="outline" disabled={pending} onclick={lifecycle.unmute}>Unmute</Button>
{/if}
{#if actions.release && situation.holdUntil}
	<span class="text-xs text-muted-foreground">
		Held until
		<Timestamp value={situation.holdUntil} />
	</span>
	<Button size="sm" variant="outline" disabled={pending} onclick={lifecycle.release}>Release</Button>
{/if}

{#if situation.canDeclareIncident}
	<Button
		size="sm"
		variant={lifecycle.declareIncidentPrimary ? "default" : "outline"}
		href={declareIncidentHref(situation.linkRef)}
	>
		Declare incident
	</Button>
{/if}

{#if hasMoreActions}
	<DropdownMenu.Root>
		<DropdownMenu.Trigger>
			{#snippet child({ props })}
				<Button {...props} size="icon-sm" variant="outline" aria-label="More situation actions">
					<RiMoreLine />
				</Button>
			{/snippet}
		</DropdownMenu.Trigger>
		<DropdownMenu.Content align="end" class="w-48">
			<DropdownMenu.Group>
				{#if actions.mute}
					<DropdownMenu.Item disabled={pending} onSelect={lifecycle.openMuteDialog}>
						Mute…
					</DropdownMenu.Item>
				{/if}
				{#if actions.merge}
					<DropdownMenu.Item disabled={pending} onSelect={lifecycle.openMergeDialog}>
						Merge into…
					</DropdownMenu.Item>
				{/if}
				{#if actions.keepOpen}
					<DropdownMenu.Item disabled={pending} onSelect={lifecycle.keepOpen}>
						Keep open
					</DropdownMenu.Item>
				{/if}
				{#if actions.close}
					<DropdownMenu.Item disabled={pending} onSelect={lifecycle.openCloseDialog}>
						Close
					</DropdownMenu.Item>
				{/if}
			</DropdownMenu.Group>
		</DropdownMenu.Content>
	</DropdownMenu.Root>
{/if}
