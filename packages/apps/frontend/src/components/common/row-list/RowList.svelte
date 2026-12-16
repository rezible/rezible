<script lang="ts">
	import type { Snippet } from "svelte";
	import type { HTMLAttributes } from "svelte/elements";
	import { cn } from "$lib/utils";

	type Props = HTMLAttributes<HTMLUListElement | HTMLOListElement> & {
		ordered?: boolean;
		label?: string;
		children: Snippet;
	};

	const { ordered = false, label, class: className, children, ...restProps }: Props = $props();
</script>

{#if ordered}
	<ol
		data-slot="row-list"
		aria-label={label}
		class={cn("divide-y overflow-x-hidden overflow-y-auto rounded-lg border bg-card", className)}
		{...restProps}
	>
		{@render children()}
	</ol>
{:else}
	<ul
		data-slot="row-list"
		aria-label={label}
		class={cn("divide-y overflow-x-hidden overflow-y-auto rounded-lg border bg-card", className)}
		{...restProps}
	>
		{@render children()}
	</ul>
{/if}
