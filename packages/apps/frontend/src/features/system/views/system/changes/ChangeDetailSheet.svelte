<script lang="ts">
	import { createQuery } from "@tanstack/svelte-query";
	import { getChangeProposalOptions, getRuntimeChangeOptions } from "$lib/api";
	import { formatTime } from "$lib/time";
	import * as Sheet from "$components/ui/sheet";
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";
	import {
		linkageCoverageLabel,
		matchMethodLabel,
		proposalStateLabel,
		runtimeChangePlace,
		type ChangeSelection,
	} from "./labels";

	type Props = {
		selection: ChangeSelection | undefined;
		onSelect: (selection: ChangeSelection) => void;
		onClose: () => void;
	};
	const { selection, onSelect, onClose }: Props = $props();

	const proposalQuery = createQuery(() => ({
		...getChangeProposalOptions({ path: { id: selection?.id ?? "" } }),
		enabled: selection?.kind === "proposal",
	}));
	const runtimeQuery = createQuery(() => ({
		...getRuntimeChangeOptions({ path: { id: selection?.id ?? "" } }),
		enabled: selection?.kind === "runtime",
	}));

	const proposal = $derived(selection?.kind === "proposal" ? proposalQuery.data?.data : undefined);
	const runtime = $derived(selection?.kind === "runtime" ? runtimeQuery.data?.data : undefined);
	const shortSha = (sha: string | undefined) => (sha ? sha.slice(0, 7) : "unknown");

	function closeWhenDismissed(open: boolean) {
		if (!open && selection) onClose();
	}
</script>

<Sheet.Root open={selection !== undefined} onOpenChange={closeWhenDismissed}>
	<Sheet.Content class="overflow-y-auto sm:max-w-lg">
		{#if selection?.kind === "proposal"}
			<LoadingQueryWrapper query={proposalQuery} feedbackOnly />
			{#if proposal}
				{@const attrs = proposal.attributes}
				<Sheet.Header>
					<Sheet.Title>#{attrs.number} {attrs.title}</Sheet.Title>
					<Sheet.Description>
						{proposalStateLabel(attrs)} · {attrs.repositoryName} · {attrs.author}
					</Sheet.Description>
				</Sheet.Header>
				<div class="flex flex-col gap-4 px-4 pb-4 text-sm">
					<section class="flex flex-col gap-2">
						<h3 class="font-medium">Revisions</h3>
						{#each attrs.revisions as revision (revision.id)}
							<div class="flex flex-wrap items-center gap-2 text-muted-foreground">
								<span class="font-mono">
									{shortSha(revision.baseSha)}…{shortSha(revision.headSha)}
								</span>
								<span>{formatTime(revision.recordedAt)}</span>
								<span>
									{revision.changedFiles} file{revision.changedFiles === 1
										? ""
										: "s"}{revision.filesTruncated ? " (not all listed)" : ""}
								</span>
								{#if revision.current}
									<Badge variant="outline">Current</Badge>
								{/if}
							</div>
						{:else}
							<p class="text-muted-foreground">No revisions recorded.</p>
						{/each}
					</section>
					<section class="flex flex-col gap-2">
						<h3 class="font-medium">Linked runtime changes</h3>
						{#each attrs.links as link (link.runtimeChange.id)}
							<div class="flex flex-col">
								<button
									type="button"
									class="text-left hover:underline"
									onclick={() => onSelect({ kind: "runtime", id: link.runtimeChange.id })}
								>
									<span class="capitalize">{link.runtimeChange.kind}</span>
									to {runtimeChangePlace(link.runtimeChange)}
									{#if link.runtimeChange.rolloutStatus}
										({link.runtimeChange.rolloutStatus})
									{/if}
								</button>
								<span class="text-muted-foreground">
									{formatTime(link.runtimeChange.occurredAt)} · {matchMethodLabel(
										link.matchMethod
									)}
								</span>
							</div>
						{:else}
							<p class="text-muted-foreground">Not linked to any runtime change.</p>
						{/each}
					</section>
				</div>
				{#if attrs.externalUrl}
					<Sheet.Footer>
						<Button
							variant="outline"
							href={attrs.externalUrl}
							target="_blank"
							rel="noopener noreferrer"
						>
							Open source
						</Button>
					</Sheet.Footer>
				{/if}
			{/if}
		{:else if selection?.kind === "runtime"}
			<LoadingQueryWrapper query={runtimeQuery} feedbackOnly />
			{#if runtime}
				{@const attrs = runtime.attributes}
				<Sheet.Header>
					<Sheet.Title>
						{attrs.subjects.map((subject) => subject.displayName).join(", ") || "Unnamed subject"}
					</Sheet.Title>
					<Sheet.Description>
						<span class="capitalize">{attrs.kind}</span>
						to {runtimeChangePlace(attrs)} · {formatTime(attrs.occurredAt)}
					</Sheet.Description>
				</Sheet.Header>
				<div class="flex flex-col gap-4 px-4 pb-4 text-sm">
					{#if attrs.deployment}
						{@const deployment = attrs.deployment}
						<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1">
							<dt class="text-muted-foreground">Status</dt>
							<dd class="capitalize">{deployment.rolloutStatus}</dd>
							{#if deployment.versionLabel}
								<dt class="text-muted-foreground">Version</dt>
								<dd>{deployment.versionLabel}</dd>
							{/if}
							{#if deployment.revisionSha}
								<dt class="text-muted-foreground">Revision</dt>
								<dd class="font-mono">{shortSha(deployment.revisionSha)}</dd>
							{/if}
							{#if linkageCoverageLabel(deployment.linkageCoverage)}
								<dt class="text-muted-foreground">Proposal coverage</dt>
								<dd>{linkageCoverageLabel(deployment.linkageCoverage)}</dd>
							{/if}
						</dl>
						{#if deployment.revertsChangePointId}
							{@const reverted = deployment.revertsChangePointId}
							<Button
								variant="outline"
								size="sm"
								onclick={() => onSelect({ kind: "runtime", id: reverted })}
							>
								Open the reverted deployment
							</Button>
						{/if}
					{/if}
					<section class="flex flex-col gap-2">
						<h3 class="font-medium">Linked proposals</h3>
						{#each attrs.links as link (link.proposalId)}
							<div class="flex flex-col">
								<button
									type="button"
									class="text-left hover:underline"
									onclick={() => onSelect({ kind: "proposal", id: link.proposalId })}
								>
									#{link.number}
									{link.title}
								</button>
								<span class="text-muted-foreground">
									{matchMethodLabel(link.matchMethod)}
								</span>
							</div>
						{:else}
							<p class="text-muted-foreground">No linked proposals.</p>
						{/each}
					</section>
				</div>
				{#if attrs.externalUrl}
					<Sheet.Footer>
						<Button
							variant="outline"
							href={attrs.externalUrl}
							target="_blank"
							rel="noopener noreferrer"
						>
							Open source
						</Button>
					</Sheet.Footer>
				{/if}
			{/if}
		{/if}
	</Sheet.Content>
</Sheet.Root>
