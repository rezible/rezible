<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";

	import { resolve } from "$app/paths";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import { Button } from "$components/ui/button";
	import * as Card from "$components/ui/card";
	import { OperationalLearnings } from "$features/learnings/components/operational-learnings";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";

	import { initServiceViewController } from "./controller.svelte";
	import Health from "./health/Health.svelte";
	import WatchDefinition from "./watch-definition/WatchDefinition.svelte";
	import WatchForm from "./watch-form/WatchForm.svelte";

	const { id }: IdProp = $props();

	const ctrl = initServiceViewController(() => id);

	registerPageDescriptor(() => ({
		title: ctrl.serviceName,
		parents: [{ label: "System", path: resolve("/system/[[view=systemView]]", { view: "catalogue" }) }],
	}));

	// Adding waits for the watch list, which carries the read estimate the form shows.
	const canAdd = $derived(ctrl.canEdit && ctrl.editingId === undefined && ctrl.readEstimate !== undefined);
	const missingInstallation = $derived(ctrl.metricInstallations.length === 0);
	const learningSubject = $derived({ kind: "entity" as const, id });
</script>

<!-- Sized by its content, not stretched to the scroll body, so the cards keep their height and the page scrolls. -->
<div class="flex max-w-4xl flex-col gap-4 self-start p-4">
	<Health entityId={id} entityName={ctrl.serviceName} />
	<Card.Root>
		<Card.Header>
			<Card.Title>Watch definitions</Card.Title>
			<Card.Description>
				A watch definition creates a watch for each deployment in one environment or segment,
				comparing the service's error rate before and after it. Definitions start in shadow mode:
				their watches send no notices.
			</Card.Description>
			{#if canAdd}
				<Card.Action>
					<Button size="sm" variant="outline" disabled={missingInstallation} onclick={ctrl.openNew}>
						<RiAddLine data-icon="inline-start" />
						Add watch definition
					</Button>
				</Card.Action>
			{/if}
		</Card.Header>
		<Card.Content class="flex flex-col">
			{#if canAdd && missingInstallation}
				<p class="text-sm text-muted-foreground">
					Connect a metrics installation that reads watch metrics to add a watch definition.
				</p>
			{/if}
			{#if ctrl.verifyError}
				<InlineAlert bind:error={ctrl.verifyError} />
			{/if}
			{#if ctrl.isNew}
				<div class="border-b pb-4">
					<WatchForm />
				</div>
			{/if}
			<LoadingQueryWrapper query={ctrl.definitionsQuery}>
				{#snippet view(definitions)}
					{#if definitions.length === 0 && !ctrl.isNew}
						<p class="text-sm text-muted-foreground">The service has no watch definitions.</p>
					{/if}
					<div class="flex flex-col divide-y">
						{#each definitions as definition (definition.id)}
							{#if ctrl.editingId === definition.id}
								<div class="py-3">
									<WatchForm />
								</div>
							{:else}
								<WatchDefinition {definition} />
							{/if}
						{/each}
					</div>
				{/snippet}
			</LoadingQueryWrapper>
		</Card.Content>
	</Card.Root>
	<Card.Root>
		<Card.Content>
			{#key id}
				<OperationalLearnings subject={learningSubject} />
			{/key}
		</Card.Content>
	</Card.Root>
</div>
