<script lang="ts">
	import "$src/app.css";
	import type { LayoutProps } from "./$types";
	import { QueryClientProvider } from "@tanstack/svelte-query";
	import { AppRoot } from "$features/app";

	const { data, children }: LayoutProps = $props();
</script>

<QueryClientProvider client={data.queryClient}>
	<AppRoot>{@render children()}</AppRoot>
</QueryClientProvider>
