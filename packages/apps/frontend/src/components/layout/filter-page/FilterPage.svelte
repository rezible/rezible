<script lang="ts">
	import type { Snippet } from "svelte";
	import RiFilter3Line from "remixicon-svelte/icons/filter-3-line";
	import { Button } from "$components/ui/button";
	import * as Sheet from "$components/ui/sheet";
	import Panel from "$components/common/panel/Panel.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import { IsMobile } from "$lib/hooks/is-mobile.svelte";
	import { cn } from "$lib/utils";

	type Props = {
		/** The search input first, then one labelled dropdown per filter, stacked in the filter card. */
		filters?: Snippet;
		/** Number of filters that differ from their defaults. */
		activeFilters?: number;
		/** Resets every filter; shown when any filter is active. */
		onclear?: () => void;
		/** Whether the surrounding PageCanvas adds outer page padding. */
		padded?: boolean;
		children: Snippet;
	};
	const { filters, activeFilters = 0, onclear, padded = true, children }: Props = $props();

	const id = $props.id();
	// Below Tailwind's xl breakpoint the filter column moves into a sheet.
	const filtersInSheet = new IsMobile(1280);
	let sheetOpen = $state(false);
</script>

{#snippet filterControls()}
	<div class="flex flex-col gap-5">
		{@render filters?.()}
	</div>
{/snippet}

{#snippet clearButton()}
	{#if onclear && activeFilters > 0}
		<Button variant="link" size="inline" onclick={onclear}>Clear filters</Button>
	{/if}
{/snippet}

<PageCanvas {padded} fill>
	<div
		class={cn(
			"flex min-h-0 flex-1 flex-col gap-4",
			filters && "xl:grid xl:grid-cols-[240px_minmax(0,1fr)] xl:grid-rows-[minmax(0,1fr)] xl:gap-6"
		)}
	>
		{#if filters}
			{#if filtersInSheet.current}
				<Sheet.Root bind:open={sheetOpen}>
					<Sheet.Trigger>
						{#snippet child({ props })}
							<Button {...props} variant="outline" class="self-start">
								<RiFilter3Line aria-hidden="true" />
								Filters
								{#if activeFilters > 0}
									<span class="tabular-nums text-muted-foreground">({activeFilters})</span>
								{/if}
							</Button>
						{/snippet}
					</Sheet.Trigger>
					<Sheet.Content side="left" class="gap-5 p-4">
						<Sheet.Header class="flex-row items-center justify-between p-0 pr-8">
							<Sheet.Title>Filters</Sheet.Title>
							{@render clearButton()}
						</Sheet.Header>
						{@render filterControls()}
					</Sheet.Content>
				</Sheet.Root>
			{:else}
				<Panel as="aside" aria-labelledby={`${id}-filters`} class="flex flex-col gap-4 self-start">
					<header class="flex min-h-6 items-center justify-between gap-2">
						<h2 id={`${id}-filters`} class="text-sm font-semibold">Filters</h2>
						{@render clearButton()}
					</header>
					{@render filterControls()}
				</Panel>
			{/if}
		{/if}

		<!-- The page fills the viewport and the list card inside the column scrolls its own rows. -->
		<section aria-label="Results" class="flex min-h-0 min-w-0 flex-1 flex-col gap-2">
			{@render children()}
		</section>
	</div>
</PageCanvas>
