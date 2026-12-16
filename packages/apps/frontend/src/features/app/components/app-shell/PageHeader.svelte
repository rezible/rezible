<script lang="ts">
	import { useAppShell, type PageDescriptor } from "$lib/app-shell.svelte";
	import * as Sidebar from "$components/ui/sidebar";
	import * as Tooltip from "$components/ui/tooltip";
	import * as Breadcrumb from "$components/ui/breadcrumb";
	import { Separator } from "$components/ui/separator";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import RelatedObjectLinks from "./RelatedObjectLinks.svelte";

	type Props = {
		descriptor: PageDescriptor;
	};
	const { descriptor }: Props = $props();

	const shell = useAppShell();

	const parents = $derived(descriptor.parents ?? []);
	const related = $derived(descriptor.related ?? []);
	const showActionSeparator = $derived(related.length > 0 && !!descriptor.pageActions);
	const showCurrentTitle = $derived(!descriptor.contentHeading || !!descriptor.showBreadcrumbTitle);
	const showCurrentItem = $derived(showCurrentTitle || !!descriptor.reference);
	const currentCrumbClass =
		"min-w-0 max-w-[56ch] truncate text-sm font-medium text-foreground outline-none";

	const trackHeaderHeading = (node: HTMLElement) => {
		shell.setHeaderHeading(node);
		return {
			destroy() {
				shell.beforeHeaderHeadingUnmount(node);
			},
		};
	};
</script>

<header class="flex h-14 shrink-0 items-center gap-3 border-b bg-card px-(--page-inset)">
	<div class="flex min-w-0 flex-1 items-center gap-2">
		<Tooltip.Root>
			<Tooltip.Trigger>
				{#snippet child({ props })}
					<Sidebar.Trigger
						{...props}
						class="-ms-1.5 shrink-0 text-muted-foreground hover:text-foreground"
					/>
				{/snippet}
			</Tooltip.Trigger>
			<Tooltip.Content side="bottom">Toggle sidebar</Tooltip.Content>
		</Tooltip.Root>
		<Separator orientation="vertical" class="h-5!" />
		<Breadcrumb.Root class="min-w-0">
			<Breadcrumb.List class="flex-nowrap">
				{#each parents as parent, index (parent.path)}
					{@const isLastParent = index === parents.length - 1}
					<Breadcrumb.Item class={isLastParent ? undefined : "max-sm:hidden"}>
						<Breadcrumb.Link
							href={parent.path}
							class="text-sm whitespace-nowrap text-muted-foreground hover:text-foreground"
						>
							{parent.label}
						</Breadcrumb.Link>
					</Breadcrumb.Item>
					{#if !isLastParent || showCurrentItem}
						<Breadcrumb.Separator
							class={isLastParent
								? "text-muted-foreground/60"
								: "text-muted-foreground/60 max-sm:hidden"}
						/>
					{/if}
				{/each}
				{#if showCurrentItem}
					<Breadcrumb.Item class="min-w-0">
						{#if descriptor.reference && showCurrentTitle}
							<span class="shrink-0 text-sm whitespace-nowrap text-muted-foreground">
								{descriptor.reference}
							</span>
						{:else if descriptor.reference}
							<span
								aria-current="page"
								class="shrink-0 text-sm font-medium whitespace-nowrap text-foreground"
							>
								{descriptor.reference}
							</span>
						{/if}
						{#if showCurrentTitle}
							{#if descriptor.contentHeading}
								<span aria-current="page" title={descriptor.title} class={currentCrumbClass}>
									{descriptor.title}
								</span>
							{:else}
								<h1
									use:trackHeaderHeading
									tabindex="-1"
									title={descriptor.title}
									class={currentCrumbClass}
								>
									{descriptor.title}
								</h1>
							{/if}
						{/if}
					</Breadcrumb.Item>
				{/if}
			</Breadcrumb.List>
		</Breadcrumb.Root>
		{#if descriptor.status}
			<StatusBadge status={descriptor.status} class="ms-1 shrink-0" />
		{/if}
	</div>
	<div class="flex shrink-0 items-center gap-2">
		{#if related.length}
			<RelatedObjectLinks links={related} />
		{/if}
		{#if showActionSeparator}
			<Separator orientation="vertical" class="mx-1 h-5! max-sm:hidden" />
		{/if}
		{@render descriptor.pageActions?.()}
	</div>
</header>
