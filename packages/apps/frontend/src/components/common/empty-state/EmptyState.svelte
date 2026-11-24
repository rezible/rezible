<script lang="ts">
	import type { Snippet } from "svelte";

	import * as Empty from "$components/ui/empty";
	import { cn } from "$lib/utils";

	type Props = {
		message: string;
		// Says why the page is empty, such as where its data comes from.
		detail?: string;
		// Ways out, such as clearing a filter or going to the integrations list.
		actions?: Snippet;
		class?: string;
	};

	const { message, detail, actions, class: className }: Props = $props();
</script>

<Empty.Root class={cn("flex-none rounded-lg border bg-card", className)}>
	<Empty.Header>
		<Empty.Title>{message}</Empty.Title>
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
