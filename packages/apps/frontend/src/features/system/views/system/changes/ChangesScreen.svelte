<script lang="ts">
	import { page } from "$app/state";
	import * as Tabs from "$components/ui/tabs";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import ProposalsList from "./ProposalsList.svelte";
	import RuntimeChangesList from "./RuntimeChangesList.svelte";
	import ChangeDetailSheet from "./ChangeDetailSheet.svelte";
	import type { ChangeSelection } from "./labels";

	let tab = $state("proposals");
	// A link to a proposal opens it.
	const linkedProposalId = page.url.searchParams.get("proposal");
	let selection = $state<ChangeSelection | undefined>(
		linkedProposalId ? { kind: "proposal", id: linkedProposalId } : undefined
	);
	const select = (next: ChangeSelection) => (selection = next);
</script>

<PageCanvas>
	<section class="flex min-w-0 flex-col gap-3" aria-label="Changes">
		<Tabs.Root bind:value={tab}>
			<Tabs.List variant="line">
				<Tabs.Trigger value="proposals">Proposals</Tabs.Trigger>
				<Tabs.Trigger value="runtime">Runtime changes</Tabs.Trigger>
			</Tabs.List>
			<Tabs.Content value="proposals">
				<ProposalsList onSelect={select} />
			</Tabs.Content>
			<Tabs.Content value="runtime">
				<RuntimeChangesList onSelect={select} />
			</Tabs.Content>
		</Tabs.Root>
		<ChangeDetailSheet {selection} onSelect={select} onClose={() => (selection = undefined)} />
	</section>
</PageCanvas>
