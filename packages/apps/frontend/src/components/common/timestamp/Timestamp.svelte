<script lang="ts">
	import {
		formatClockTime,
		formatCompactTime,
		formatRelativeTime,
		formatShortDateTime,
		formatTime,
	} from "$lib/time";
	import { cn } from "$lib/utils";

	type Props = {
		value: string | null | undefined;
		/**
		 * - "full": date, time and zone
		 * - "compact": time today, otherwise date
		 * - "relative": "12m ago" / "4h ago" under 24h, otherwise short date + time
		 * - "clock": "21:38" for event logs and timelines
		 * - "short": "15 Dec, 21:42" without timezone
		 */
		style?: "full" | "compact" | "relative" | "clock" | "short";
		/** Optional reference instant (ms) for relative formatting. */
		now?: number;
		class?: string;
	};

	const { value, style = "full", now, class: className }: Props = $props();

	const fullText = $derived(formatTime(value));
	const text = $derived.by(() => {
		switch (style) {
			case "compact":
				return formatCompactTime(value, undefined, now);
			case "relative":
				return formatRelativeTime(value, undefined, now);
			case "clock":
				return formatClockTime(value);
			case "short":
				return formatShortDateTime(value, undefined, now);
			default:
				return fullText;
		}
	});
</script>

<time
	datetime={value ?? undefined}
	title={style === "full" ? undefined : fullText}
	class={cn("tabular-nums", className)}
>
	{text}
</time>
