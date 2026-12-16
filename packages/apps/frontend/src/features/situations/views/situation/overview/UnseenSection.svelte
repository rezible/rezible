<script lang="ts">
	import { resolve } from "$app/paths";
	import { Button } from "$components/ui/button";
	import { Skeleton } from "$components/ui/skeleton";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import type { UnseenState } from "$features/situations/lib/brief";
	import { useUserSessionState } from "$lib/user-session.svelte";
	import { useSituationOverviewController } from "./controller.svelte";

	type Props = { state: UnseenState };
	const { state }: Props = $props();

	const controller = useSituationOverviewController();
	const session = useUserSessionState();
</script>

<section aria-labelledby="unseen-title" class="flex flex-col gap-3">
	<SectionHeading id="unseen-title" title="What Rezible cannot see">
		{#snippet actions()}
			{#if session.isAdmin && state.kind === "entries"}
				<Button variant="outline" size="sm" href={resolve("/settings/integrations")}>
					Connect integrations
				</Button>
			{/if}
		{/snippet}
	</SectionHeading>

	{#if state.kind === "loading"}
		<div class="flex flex-col gap-2" aria-label="Loading what Rezible cannot see">
			<Skeleton class="h-5 w-3/5" />
		</div>
	{:else if state.kind === "error"}
		<div role="alert" class="flex flex-wrap items-center gap-3 text-sm">
			<span>What Rezible cannot see is unavailable.</span>
			<Button variant="outline" size="sm" onclick={controller.run.retryBrief}>Retry</Button>
		</div>
	{:else}
		<RowList label="What Rezible cannot see">
			{#each state.entries as entry (entry.key)}
				<li class="px-4 py-3 text-sm wrap-anywhere">{entry.text}</li>
			{/each}
		</RowList>
	{/if}
</section>
