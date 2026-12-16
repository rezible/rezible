<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";

	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";
	import * as Field from "$components/ui/field";
	import { Spinner } from "$components/ui/spinner";
	import { Switch } from "$components/ui/switch";
	import type { EntityHealthProfileView } from "$lib/api";

	import { useEntityHealthController } from "../controller.svelte";
	import { initHealthEditorController } from "./controller.svelte";
	import HealthCheckForm from "./health-check-form/HealthCheckForm.svelte";
	import InterruptionDialog from "./interruption-dialog/InterruptionDialog.svelte";

	type Props = {
		view: EntityHealthProfileView;
	};
	const { view }: Props = $props();

	const health = useEntityHealthController();
	// The editor starts from the profile as loaded when it opened; a reload replaces it explicitly.
	// svelte-ignore state_referenced_locally
	const editor = initHealthEditorController(health, view);

	const canRemove = $derived(editor.drafts.length > 1);
	const eligibility = $derived(editor.view.eligibility);
	const cost = $derived(editor.view.cost);
</script>

<form
	class="flex flex-col gap-4"
	onsubmit={(event) => {
		event.preventDefault();
		editor.requestSave();
	}}
>
	<div class="flex flex-col gap-1">
		<h4 class="text-[15px] leading-[22px] font-semibold">
			{#if editor.isNew}
				Configure health in {health.environmentName}
			{:else}
				Edit version {editor.version} in {health.environmentName}
			{/if}
		</h4>
		<p class="text-xs text-muted-foreground">
			Each check judges a maximum request error ratio for this entity in this environment. Health is
			informational: it opens no situations and sends no notices.
		</p>
	</div>

	{#if health.installationsError}
		<div role="alert" class="flex flex-col gap-2">
			<InlineAlert error={health.installationsError} dismissable={false} />
			<div>
				<Button size="sm" variant="outline" onclick={health.retryInstallations}>Retry</Button>
			</div>
		</div>
	{:else if health.installationsLoaded && health.metricInstallations.length === 0}
		<p class="text-sm text-muted-foreground">
			No metrics installation is connected. Connect one that reads watch metrics to preview a check's
			read.
		</p>
	{/if}

	<div class="flex flex-col divide-y border-y">
		{#each editor.drafts as draft, index (draft.key)}
			<HealthCheckForm bind:draft={editor.drafts[index]} {canRemove} />
		{/each}
	</div>

	<div>
		<Button variant="outline" size="sm" onclick={editor.addCheck}>
			<RiAddLine data-icon="inline-start" />
			Add check
		</Button>
	</div>

	<section class="flex flex-col gap-2 text-sm" aria-label="Polling">
		<Field.Field orientation="horizontal">
			<Switch id="health-profile-enabled" bind:checked={editor.enabled} />
			<Field.Label for="health-profile-enabled">Poll these checks</Field.Label>
		</Field.Field>
		<p class="text-xs text-muted-foreground tabular-nums">
			Each check reads two 5-minute buckets every {cost.pollMinutes} minutes: {cost.readsPerCheckPerDay}
			range reads a day, up to {cost.queriesPerRead} queries each. {editor.cost.checks}
			{editor.cost.checks === 1 ? "check makes" : "checks make"}
			{editor.cost.readsPerDay.toLocaleString()} reads and up to {editor.cost.maxQueriesPerDay.toLocaleString()}
			queries a day, before previews and retries.
		</p>
		{#if !(editor.enabled && editor.overPollingLimit)}
			<p class="text-xs text-muted-foreground tabular-nums">
				The organization polls {eligibility.otherEnabledChecks} other
				{eligibility.otherEnabledChecks === 1 ? "check" : "checks"}, of at most {eligibility.maxEnabledChecks}.
			</p>
		{/if}
		{#if editor.enabled}
			{#each editor.enablementBlockers as blocker (blocker)}
				<p class="text-xs text-destructive">{blocker}</p>
			{/each}
		{/if}
	</section>

	{#if editor.saveBlockers.length > 0}
		<ul class="flex flex-col text-xs text-muted-foreground">
			{#each editor.saveBlockers as blocker (blocker)}
				<li>{blocker}</li>
			{/each}
		</ul>
	{/if}

	<!-- Save errors sit beside Save, where the outcome of saving is looked for. -->
	{#if editor.versionConflict}
		<Alert.Root variant="destructive" role="alert">
			<Alert.Title>The profile changed since it was loaded</Alert.Title>
			<Alert.Description>
				Someone saved another version. Reload it to edit the current version; your edits here are
				discarded.
			</Alert.Description>
			<Alert.Action>
				<Button size="sm" variant="outline" onclick={editor.reload}>Reload</Button>
			</Alert.Action>
		</Alert.Root>
	{/if}

	{#if editor.saveError}
		<InlineAlert bind:error={editor.saveError} />
	{/if}

	<div class="flex items-center gap-2">
		<Button type="submit" size="sm" disabled={editor.saving || editor.versionConflict || !editor.canSave}>
			{#if editor.saving}
				<Spinner data-icon="inline-start" />
			{/if}
			Save
		</Button>
		<Button variant="ghost" size="sm" onclick={health.closeEditor}>Cancel</Button>
		{#if editor.unchanged}
			<span class="text-xs text-muted-foreground">No changes</span>
		{/if}
	</div>
</form>

<InterruptionDialog />
