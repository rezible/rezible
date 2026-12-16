<script lang="ts">
	import type { Snippet } from "svelte";
	import { afterNavigate } from "$app/navigation";
	import { ModeWatcher } from "mode-watcher";
	import { useAppShell } from "$lib/app-shell.svelte";
	import { cn } from "$lib/utils";
	import * as Sidebar from "$components/ui/sidebar";
	import { Spinner } from "$components/ui/spinner";
	import ViewError from "$components/layout/view-error/ViewError.svelte";
	import AppSidebar from "./app-sidebar/AppSidebar.svelte";
	import PageHeader from "./PageHeader.svelte";

	type Props = {
		children: Snippet;
	};
	const { children }: Props = $props();

	const shell = useAppShell();

	const pageDescriptor = $derived(shell.pageDescriptor);

	const trackFrameFallback = (node: HTMLElement) => {
		shell.setFrameFallback(node);
		return {
			destroy() {
				shell.setFrameFallback(null);
			},
		};
	};

	afterNavigate(({ from, to }) => {
		shell.onNavigate(from?.url?.pathname, to?.url?.pathname);
	});
</script>

<svelte:head>
	<title>{shell.documentTitle}</title>
</svelte:head>

<ModeWatcher />

{#if shell.ready}
	<Sidebar.Provider collapsed={shell.sidebarCollapsed.current} ontogglecollapsed={shell.toggleSidebar}>
		{#if shell.isSetup}
			<AppSidebar variant="sidebar" />
		{/if}
		<main class="flex h-dvh min-h-0 min-w-0 flex-1 flex-col overflow-hidden antialiased">
			<span tabindex="-1" use:trackFrameFallback class="sr-only outline-none"></span>
			{#if shell.isSetup && !!pageDescriptor}
				<PageHeader descriptor={pageDescriptor} />
			{/if}

			<div
				id="scroll-body"
				class={cn("flex min-h-0 flex-1", shell.featureRail ? "overflow-hidden" : "overflow-y-auto")}
			>
				<svelte:boundary onerror={shell.onViewError}>
					{@render children()}

					{#snippet failed(_error: unknown, reset: () => void)}
						<ViewError {reset} />
					{/snippet}
				</svelte:boundary>
			</div>
		</main>
	</Sidebar.Provider>
{:else}
	<div class="w-full h-dvh grid place-items-center">
		<Spinner />
	</div>
{/if}
