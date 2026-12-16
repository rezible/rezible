<script lang="ts">
	import RowList from "$components/common/row-list/RowList.svelte";
	import { Skeleton } from "$components/ui/skeleton";
	import { cn } from "$lib/utils";

	type Props = {
		/** Accessible label, e.g. "Loading findings". */
		label: string;
		rows?: number;
		class?: string;
	};

	const { label, rows = 3, class: className }: Props = $props();

	const titleWidths = ["w-3/5", "w-1/2", "w-2/5", "w-4/7"] as const;
	const metaWidths = ["w-24", "w-28", "w-20", "w-24"] as const;
</script>

<RowList {label} class={cn("grid auto-rows-fr", className)}>
	{#each { length: rows }, row (row)}
		<li class="flex min-h-[68px] items-center gap-3 px-4 py-3">
			<div class="flex min-w-0 flex-1 flex-col gap-2">
				<div class="flex items-center gap-1.5">
					<Skeleton class="h-4 w-12 shrink-0" />
					<Skeleton class={`h-4 ${titleWidths[row % titleWidths.length]}`} />
				</div>
				<div class="flex items-center gap-2">
					<Skeleton class="h-3.5 w-16" />
					<Skeleton class={`h-3.5 ${metaWidths[row % metaWidths.length]}`} />
				</div>
			</div>
			<Skeleton class="size-4 shrink-0 rounded-sm" />
		</li>
	{/each}
</RowList>
