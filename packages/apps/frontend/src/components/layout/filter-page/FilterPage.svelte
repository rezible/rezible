<script lang="ts">
	import type { Snippet } from "svelte";
	import RiFilter3Line from "remixicon-svelte/icons/filter-3-line";
	import { Button } from "$components/ui/button";
	import * as Sheet from "$components/ui/sheet";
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
		children: Snippet;
	};
	const { filters, activeFilters = 0, onclear, children }: Props = $props();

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

<PageCanvas>
	<div
		class={cn(
			"flex flex-col gap-4",
			filters && "xl:grid xl:grid-cols-[240px_minmax(0,1fr)] xl:items-start xl:gap-6"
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
				<aside
					aria-labelledby={`${id}-filters`}
					class="sticky top-6 flex flex-col gap-4 rounded-lg border bg-card p-4"
				>
					<header class="flex min-h-6 items-center justify-between gap-2">
						<h2 id={`${id}-filters`} class="text-sm font-semibold">Filters</h2>
						{@render clearButton()}
					</header>
					{@render filterControls()}
				</aside>
			{/if}
		{/if}

		<section aria-label="Results" class="flex min-w-0 flex-col gap-2">
			{@render children()}
		</section>
	</div>
</PageCanvas>
