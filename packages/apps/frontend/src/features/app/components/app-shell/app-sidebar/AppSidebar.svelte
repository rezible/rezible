<script lang="ts">
	import type { ComponentProps } from "svelte";
	import * as Sidebar from "$components/ui/sidebar";
	import { cn } from "$lib/utils";
	import NavMenuItem from "./NavMenuItem.svelte";
	import NavUserMenu from "./NavUserMenu.svelte";
	import { initAppSidebarController } from "./controller.svelte";
	import RiArrowLeftLine from "remixicon-svelte/icons/arrow-left-line";
	import RiSettings3Line from "remixicon-svelte/icons/settings-3-line";

	let {
		ref = $bindable(null),
		collapsible = "icon",
		...restProps
	}: ComponentProps<typeof Sidebar.Root> = $props();

	const controller = initAppSidebarController();
</script>

<!-- The page header holds the collapse toggle, and items keep their left offsets in both widths, so nothing moves
	when the sidebar collapses. -->
<Sidebar.Root bind:ref {collapsible} class="border-sidebar-border" {...restProps}>
	<Sidebar.Header
		class={cn(controller.isDefault && "h-14 shrink-0 justify-center border-b border-sidebar-border p-0")}
	>
		{#if controller.isDefault}
			<!-- The same left padding in both states centres the logo in the 56px rail, so it does not move on collapse. -->
			<a
				href="/"
				aria-label="Rezible home"
				data-sveltekit-preload-data={controller.preloadHome}
				data-sveltekit-preload-code={controller.preloadHome}
				class="flex h-14 items-center gap-2 rounded-md px-3.5 focus-visible:outline-2 focus-visible:outline-offset-[-4px] focus-visible:outline-sidebar-ring"
			>
				<img src="/images/logo.svg" alt="" class="size-7 max-w-none shrink-0" />
				{#if controller.expanded}
					<span class="text-base font-semibold">Rezible</span>
				{/if}
			</a>
		{:else}
			<Sidebar.Menu>
				<NavMenuItem item={{ label: "Back to app", href: "/", icon: RiArrowLeftLine }} />
			</Sidebar.Menu>
		{/if}

		{#if controller.showSearch}
			{@const placeholder = controller.model.search?.placeholder}
			<Sidebar.Input bind:value={controller.searchQuery} {placeholder} aria-label={placeholder} />
		{/if}
	</Sidebar.Header>

	<Sidebar.Content>
		{#each controller.groups as group (group.label ?? group.items.map((item) => item.href).join("|"))}
			<Sidebar.Group>
				{#if group.label && controller.expanded}
					<Sidebar.GroupLabel>{group.label}</Sidebar.GroupLabel>
				{/if}
				<Sidebar.GroupContent>
					<Sidebar.Menu class="gap-1">
						{#each group.items as item (item.href)}
							<NavMenuItem {item} />
						{/each}
					</Sidebar.Menu>
				</Sidebar.GroupContent>
			</Sidebar.Group>
		{/each}
	</Sidebar.Content>

	<Sidebar.Footer>
		{#if controller.isDefault}
			<Sidebar.Menu class="gap-1">
				<NavMenuItem item={{ label: "Settings", href: "/settings", icon: RiSettings3Line }} />
			</Sidebar.Menu>
		{/if}
		<NavUserMenu />
	</Sidebar.Footer>
</Sidebar.Root>
