<script lang="ts">
	import * as Sheet from "$components/ui/sheet";
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import AlertEpisodeDetail from "$features/signals/components/alert-episode-detail/AlertEpisodeDetail.svelte";
	import { initSituationSourceSheetController } from "./controller.svelte";
	import type { KnowledgeGraphEvidenceAttributes } from "$lib/api";
	import type { SourceTarget } from "$features/situations/lib/model";
	import { observationLinkHref } from "$features/situations/lib/routes";

	type Props = {
		target: SourceTarget | undefined;
		onClose: () => void;
	};

	let { target, onClose }: Props = $props();

	const controller = initSituationSourceSheetController(() => target);

	const directRecord = $derived(controller.directRecord);
	const evidenceAttributes = $derived(controller.evidenceAttributes);

	function closeWhenDismissed(open: boolean) {
		if (!open && target) {
			onClose();
		}
	}
</script>

{#snippet evidenceDetails(attributes: KnowledgeGraphEvidenceAttributes)}
	<dl class="flex flex-col gap-4">
		<div>
			<dt class="text-muted-foreground">Assertion</dt>
			<dd class="whitespace-pre-wrap wrap-anywhere">
				{attributes.assertion || "Assertion unavailable."}
			</dd>
		</div>
		<div>
			<dt class="text-muted-foreground">Kind</dt>
			<dd>{controller.evidenceKindLabel}</dd>
		</div>
		<div>
			<dt class="text-muted-foreground">Effective time</dt>
			<dd><Timestamp value={attributes.effectiveAt} /></dd>
		</div>
		{#if attributes.subjectState.displayName}
			<div>
				<dt class="text-muted-foreground">Subject</dt>
				<dd class="wrap-anywhere">{attributes.subjectState.displayName}</dd>
			</div>
		{/if}
		{#if attributes.subjectState.description}
			<div>
				<dt class="text-muted-foreground">Subject description</dt>
				<dd class="whitespace-pre-wrap wrap-anywhere">
					{attributes.subjectState.description}
				</dd>
			</div>
		{/if}
	</dl>
{/snippet}

<Sheet.Root open={target !== undefined} onOpenChange={closeWhenDismissed}>
	<Sheet.Content class="overflow-y-auto sm:max-w-lg">
		<Sheet.Header>
			<Sheet.Title>{controller.title}</Sheet.Title>
			<Sheet.Description>{controller.description}</Sheet.Description>
		</Sheet.Header>

		{#if directRecord}
			<dl class="flex flex-col gap-4 px-4 pb-4 text-sm">
				<div>
					<dt class="text-muted-foreground">Identity</dt>
					<dd class="font-mono text-xs wrap-anywhere">{directRecord.id}</dd>
				</div>
				<div>
					<dt class="text-muted-foreground">Type</dt>
					<dd>{directRecord.type}</dd>
				</div>
				<div>
					<dt class="text-muted-foreground">{directRecord.timeLabel}</dt>
					<dd><Timestamp value={directRecord.at} /></dd>
				</div>
				<div>
					<dt class="text-muted-foreground">Source content</dt>
					<dd class="whitespace-pre-wrap wrap-anywhere">
						{directRecord.content || "Source content unavailable."}
					</dd>
				</div>
				{#each directRecord.fields as field (field.label)}
					<div>
						<dt class="text-muted-foreground">{field.label}</dt>
						<dd class="whitespace-pre-wrap wrap-anywhere">{field.value}</dd>
					</div>
				{/each}
				{#if directRecord.alertEpisodeId}
					<AlertEpisodeDetail episodeId={directRecord.alertEpisodeId} />
				{/if}
			</dl>
			<Sheet.Footer>
				{#if directRecord.detailLink}
					<Button variant="outline" href={observationLinkHref(directRecord.detailLink.target)}>
						{directRecord.detailLink.label}
					</Button>
				{/if}
			</Sheet.Footer>
		{:else if target?.kind === "knowledgeEvidence"}
			<div class="flex flex-col gap-4 px-4 pb-4 text-sm">
				{#if controller.evidenceUnavailable}
					<p role="alert">Evidence is unavailable.</p>
				{:else}
					<LoadingQueryWrapper query={controller.evidenceQuery} feedback="quiet">
						{#snippet loading()}
							<div role="status" class="flex items-center gap-2 py-2 text-muted-foreground">
								<Spinner /> Loading cited evidence
							</div>
						{/snippet}
						{#snippet error()}
							<span>Evidence is unavailable.</span>
						{/snippet}
						{#snippet view()}
							{#if evidenceAttributes}
								{@render evidenceDetails(evidenceAttributes)}
							{/if}
						{/snippet}
					</LoadingQueryWrapper>
				{/if}
			</div>
		{/if}

		<Sheet.Footer>
			<Button variant="outline" onclick={onClose}>Close</Button>
		</Sheet.Footer>
	</Sheet.Content>
</Sheet.Root>
