<script lang="ts" module>
	import { tv, type VariantProps } from "tailwind-variants";

	export const panelVariants = tv({
		base: "rounded-lg border bg-card",
		variants: {
			padding: {
				none: "",
				sm: "px-3 py-2",
				md: "p-4",
			},
		},
		defaultVariants: {
			padding: "md",
		},
	});

	export type PanelPadding = VariantProps<typeof panelVariants>["padding"];
	export type PanelElement = "div" | "section" | "aside" | "dl";
</script>

<script lang="ts">
	import type { Snippet } from "svelte";
	import type { HTMLAttributes } from "svelte/elements";
	import { cn } from "$lib/utils";

	type Props = HTMLAttributes<HTMLElement> & {
		as?: PanelElement;
		padding?: PanelPadding;
		children: Snippet;
	};

	const { as = "div", padding = "md", class: className, children, ...restProps }: Props = $props();
</script>

<svelte:element this={as} class={cn(panelVariants({ padding }), className)} {...restProps}>
	{@render children()}
</svelte:element>
