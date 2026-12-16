<script lang="ts">
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { splitProseTimes } from "$lib/time";

	type Props = {
		/** Generated prose, shown as inline content with each RFC 3339 instant as a short timestamp. */
		text: string;
	};

	const { text }: Props = $props();

	const segments = $derived(splitProseTimes(text));
</script>

<!-- Inline content without a wrapper element, so it can sit inside paragraphs, spans, clamped text and links. -->
{#each segments as segment, index (index)}
	{#if segment.kind === "time"}
		<Timestamp value={segment.value} style="short" />
	{:else}
		{segment.text}
	{/if}
{/each}
