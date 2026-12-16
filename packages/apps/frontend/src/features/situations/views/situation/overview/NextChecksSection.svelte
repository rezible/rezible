<script lang="ts">
	import ProseText from "$components/common/prose-text/ProseText.svelte";
	import RowList from "$components/common/row-list/RowList.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import type { NextCheckView } from "$features/situations/lib/brief";

	type Props = { nextChecks: NextCheckView[] };
	const { nextChecks }: Props = $props();
</script>

<section aria-labelledby="next-checks-title" class="flex flex-col gap-3">
	<SectionHeading id="next-checks-title" title="Next checks" count={nextChecks.length} />
	<RowList ordered label="Next checks">
		{#each nextChecks as nextCheck, index (nextCheck.key)}
			<li class="flex min-h-[60px] items-baseline gap-3 px-4 py-3">
				<span class="w-4 shrink-0 text-sm text-muted-foreground tabular-nums">{index + 1}</span>
				<div class="flex min-w-0 flex-col gap-1">
					<p class="type-title wrap-anywhere"><ProseText text={nextCheck.check} /></p>
					<p class="text-xs leading-relaxed text-muted-foreground wrap-anywhere">
						<ProseText text={nextCheck.reason} />
					</p>
				</div>
			</li>
		{/each}
	</RowList>
</section>
