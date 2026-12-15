<script lang="ts">
	import { formatCompactTime, formatTime } from "$lib/time";
	import { cn } from "$lib/utils";

	type Props = {
		value: string | null | undefined;
		/**
		 * "full" shows the date, time and zone. "compact" is for list rows: the time alone today, otherwise the
		 * date, with the full time as the title.
		 */
		style?: "full" | "compact";
		class?: string;
	};

	const { value, style = "full", class: className }: Props = $props();

	const fullText = $derived(formatTime(value));
	const compact = $derived(style === "compact");
	const text = $derived(compact ? formatCompactTime(value) : fullText);
</script>

<time
	datetime={value ?? undefined}
	title={compact ? fullText : undefined}
	class={cn("tabular-nums", className)}
>
	{text}
</time>
