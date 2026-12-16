<script lang="ts">
	import type { Snippet } from "svelte";
	import { cn } from "$lib/utils";

	type Props = {
		/** `Fact` rows. */
		children: Snippet;
		class?: string;
	};

	const { children, class: className }: Props = $props();
</script>

<dl class={cn("flex flex-col gap-2.5 text-sm", className)}>
	{@render children()}
</dl>
