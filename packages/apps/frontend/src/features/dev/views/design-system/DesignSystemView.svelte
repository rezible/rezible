<script lang="ts">
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import FeatureNavigationRail from "$components/layout/feature-navigation-rail/FeatureNavigationRail.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
	import FoundationsSection from "./sections/FoundationsSection.svelte";
	import ControlsSection from "./sections/ControlsSection.svelte";
	import ContentSection from "./sections/ContentSection.svelte";
	import OverlaysSection from "./sections/OverlaysSection.svelte";
	import TemplatesSection from "./sections/templates/TemplatesSection.svelte";
	import DesignSystemActions from "./DesignSystemActions.svelte";

	registerPageDescriptor(() => ({
		title: "Design system",
		pageActions: actions,
	}));
</script>

{#snippet actions()}
	<DesignSystemActions />
{/snippet}

<svelte:head><title>Atlas design system · Rezible</title></svelte:head>

<FeatureNavigationRail
	route="/dev/design-system/[[section=designSystemSection]]"
	label="Design system"
	entries={[
		{ label: "Foundations", component: FoundationsSection, params: { section: undefined } },
		{ label: "Controls", component: ControlsSection, params: { section: "controls" } },
		{ label: "Content", component: ContentSection, params: { section: "content" } },
		{ label: "Overlays", component: OverlaysSection, params: { section: "overlays" } },
		{ label: "Templates", component: TemplatesSection, params: { section: "templates" } },
	]}
>
	{#snippet layout(content)}
		<PageCanvas>
			{@render content()}
		</PageCanvas>
	{/snippet}
</FeatureNavigationRail>
