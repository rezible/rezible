<script lang="ts">
	import FeatureNavigationRail from "$components/layout/feature-navigation-rail/FeatureNavigationRail.svelte";
	import { registerPageDescriptor } from "$lib/app-shell.svelte";
	import type { SystemViewParam } from "$params/systemView";
	import RiBookmarkLine from "remixicon-svelte/icons/bookmark-line";
	import RiGitCommitLine from "remixicon-svelte/icons/git-commit-line";
	import RiGitMergeLine from "remixicon-svelte/icons/git-merge-line";
	import RiListUnordered from "remixicon-svelte/icons/list-unordered";
	import RiMapLine from "remixicon-svelte/icons/map-line";
	import SystemMapView from "./map";
	import CatalogueScreen from "./catalogue/CatalogueScreen.svelte";
	import ChangesScreen from "./changes/ChangesScreen.svelte";
	import MatchesScreen from "./matches/MatchesScreen.svelte";
	import SavedViewsScreen from "./saved-views/SavedViewsScreen.svelte";
	import { initSystemViewController } from "./controller.svelte";

	type Props = { view: SystemViewParam };
	let { view }: Props = $props();

	const controller = initSystemViewController(() => view);
	registerPageDescriptor(() => ({ title: controller.title, parents: controller.parents }));
</script>

<FeatureNavigationRail
	label="System views"
	route="/system/[[view=systemView]]"
	entries={[
		{ label: "Map", params: {}, component: SystemMapView, icon: RiMapLine },
		{
			label: "Catalogue",
			params: { view: "catalogue" },
			component: CatalogueScreen,
			icon: RiListUnordered,
		},
		{
			label: "Proposed matches",
			params: { view: "matches" },
			component: MatchesScreen,
			icon: RiGitMergeLine,
		},
		{
			label: "Changes",
			params: { view: "changes" },
			component: ChangesScreen,
			icon: RiGitCommitLine,
			hidden: true,
		},
		{
			label: "Saved views",
			params: { view: "saved-views" },
			component: SavedViewsScreen,
			icon: RiBookmarkLine,
			hidden: true,
		},
	]}
/>
