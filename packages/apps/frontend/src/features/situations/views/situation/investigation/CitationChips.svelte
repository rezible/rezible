<script lang="ts">
	import type { CitationView } from "$features/situations/lib/investigation-outputs";
	import { Button } from "$components/ui/button";
	import { useSituationInvestigationController } from "./controller.svelte";
	import LearningCitation from "./LearningCitation.svelte";
	import ProviderReadCitation from "./ProviderReadCitation.svelte";

	type Props = { citations: CitationView[] };
	const { citations }: Props = $props();

	const controller = useSituationInvestigationController();

	const evidenceCitations = $derived(
		citations.filter((citation) => !citation.providerRead && !citation.learning)
	);
	const providerReadCitations = $derived(citations.filter((citation) => !!citation.providerRead));
	const learningCitations = $derived(citations.filter((citation) => !!citation.learning));
</script>

{#if citations.length}
	<div class="flex flex-col gap-2 pt-1">
		{#if evidenceCitations.length}
			<div class="flex flex-wrap items-center gap-1">
				<span class="mr-1 text-xs text-muted-foreground">Evidence</span>
				{#each evidenceCitations as citation (citation.id)}
					<Button
						variant="outline"
						size="sm"
						class="h-6 min-w-7 px-1.5 text-xs tabular-nums"
						aria-label={`Inspect evidence ${citation.number}`}
						onclick={(event) => controller.openCitation(citation, event.currentTarget)}
					>
						[{citation.number}]
					</Button>
				{/each}
			</div>
		{/if}
		{#if providerReadCitations.length}
			<ul class="flex flex-col gap-1.5">
				{#each providerReadCitations as citation (citation.id)}
					{#if citation.providerRead}
						<li>
							<ProviderReadCitation number={citation.number} read={citation.providerRead} />
						</li>
					{/if}
				{/each}
			</ul>
		{/if}
		{#if learningCitations.length}
			<ul class="flex flex-col gap-1.5">
				{#each learningCitations as citation (citation.id)}
					{#if citation.learning}
						<li>
							<LearningCitation number={citation.number} learning={citation.learning} />
						</li>
					{/if}
				{/each}
			</ul>
		{/if}
	</div>
{/if}
