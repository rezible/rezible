<script lang="ts">
	import type { Snippet } from "svelte";
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import RiExternalLinkLine from "remixicon-svelte/icons/external-link-line";

	type Props = {
		href: string;
		title: string;
		/** A human reference such as INC-3, shown muted before the title. */
		reference?: string;
		/** Opens in a new tab with an external-link icon instead of the chevron. */
		external?: boolean;
		/** A muted line under the title, such as status badges. */
		meta?: Snippet;
	};

	const { href, title, reference, external = false, meta }: Props = $props();
</script>

<!-- A linked record in a context card: one compact row with a trailing chevron. -->
<a
	{href}
	target={external ? "_blank" : undefined}
	rel={external ? "noreferrer" : undefined}
	class="group -mx-2 flex items-center justify-between gap-3 rounded-md px-2 py-1.5 text-sm transition-colors hover:bg-muted/60 focus-visible:outline-2 focus-visible:outline-ring"
>
	<span class="flex min-w-0 flex-col gap-1">
		<span class="font-medium text-foreground wrap-anywhere">
			{#if reference}
				<span class="mr-1.5 font-normal text-muted-foreground">{reference}</span>
			{/if}
			{title}
		</span>
		{#if meta}
			<span class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
				{@render meta()}
			</span>
		{/if}
	</span>
	{#if external}
		<RiExternalLinkLine class="size-4 shrink-0 text-muted-foreground/60" aria-hidden="true" />
	{:else}
		<RiArrowRightSLine
			class="size-4 shrink-0 text-muted-foreground/60 transition-colors group-hover:text-foreground"
			aria-hidden="true"
		/>
	{/if}
</a>
