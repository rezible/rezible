<script lang="ts">
	import type { Snippet } from "svelte";

	type Props = {
		label: string;
		/** The fact as text. Ignored when `children` is given. */
		value?: string | number;
		/** Shown muted when there is no value. */
		fallback?: string;
		/** `inline` puts the value right-aligned beside its label; `stacked` puts it beneath, for long values. */
		layout?: "inline" | "stacked";
		children?: Snippet;
	};

	const { label, value, fallback = "—", layout = "inline", children }: Props = $props();

	const hasValue = $derived(value !== undefined && value !== "");
</script>

{#snippet content()}
	{#if children}
		{@render children()}
	{:else if hasValue}
		{value}
	{:else}
		<span class="font-normal text-muted-foreground">{fallback}</span>
	{/if}
{/snippet}

{#if layout === "stacked"}
	<div class="flex flex-col gap-0.5">
		<dt class="text-muted-foreground">{label}</dt>
		<dd class="min-w-0 wrap-anywhere">
			{@render content()}
		</dd>
	</div>
{:else}
	<div class="flex items-baseline justify-between gap-4">
		<dt class="shrink-0 text-muted-foreground">{label}</dt>
		<dd class="min-w-0 text-right font-medium wrap-anywhere">
			{@render content()}
		</dd>
	</div>
{/if}
