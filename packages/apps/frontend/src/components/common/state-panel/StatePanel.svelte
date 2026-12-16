<script lang="ts">
	import type { Component, Snippet } from "svelte";
	import * as Empty from "$components/ui/empty";
	import Panel from "$components/common/panel/Panel.svelte";
	import { cn } from "$lib/utils";

	type Props = {
		title: string;
		/** Explains why the area is empty or what failed. */
		detail?: string;
		/** Optional icon component rendered above the title. */
		icon?: Component;
		/** `neutral` for empty states; `danger` for error states. */
		tone?: "neutral" | "danger";
		/** Ways out, such as Retry, Clear filters, or Connect integrations. */
		actions?: Snippet;
		class?: string;
	};

	const { title, detail, icon: Icon, tone = "neutral", actions, class: className }: Props = $props();
</script>

<Panel padding="none" class={cn("flex flex-col", className)} role={tone === "danger" ? "alert" : undefined}>
	<Empty.Root class="flex-1 justify-start pt-8">
		<Empty.Header>
			{#if Icon}
				<Empty.Media
					variant="icon"
					class={cn(
						"size-12 rounded-lg [&_svg:not([class*='size-'])]:size-6",
						tone === "danger"
							? "bg-status-danger text-status-danger-foreground"
							: "bg-secondary text-muted-foreground"
					)}
				>
					<Icon aria-hidden="true" />
				</Empty.Media>
			{/if}
			<Empty.Title>{title}</Empty.Title>
			{#if detail}
				<Empty.Description>{detail}</Empty.Description>
			{/if}
		</Empty.Header>
		{#if actions}
			<Empty.Content>
				{@render actions()}
			</Empty.Content>
		{/if}
	</Empty.Root>
</Panel>
