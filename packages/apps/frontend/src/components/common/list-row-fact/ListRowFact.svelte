<script lang="ts">
	import type { Snippet } from "svelte";

	type Props = {
		children: Snippet;
	};

	const { children }: Props = $props();
</script>

<!-- Whitespace between the parts is dropped by the flex layout; the gap spaces them. -->
<span data-slot="list-row-fact" class="inline-flex items-center gap-1.5 whitespace-nowrap">
	{@render children()}
</span>
