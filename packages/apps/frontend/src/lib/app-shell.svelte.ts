import { Context, PersistedState, watch, type Getter } from "runed";
import { onDestroy, type Component, type Snippet } from "svelte";
import { page } from "$app/state";
import type { ResolvedPathname } from "$app/types";
import type { StatusPresentation } from "$components/common/status-badge/status";
import { reportViewError } from "$components/layout/view-error/ViewError.svelte";
import { useUserPreferences } from "$lib/user-preferences.svelte";
import { useUserSessionState } from "$lib/user-session.svelte";

export type AppSidebarItem = {
	label: string;
	icon?: Component;
	href: string;
	subItems?: AppSidebarItem[];
};

export type AppSidebarGroup = {
	label?: string;
	items: AppSidebarItem[];
};

export type AppSidebarSearch = {
	placeholder: string;
};

export type AppSidebarModel = {
	isDefault?: boolean;
	search?: AppSidebarSearch;
	groups: AppSidebarGroup[];
};

export type PageBreadcrumb = {
	label: string;
	path: ResolvedPathname;
};

export type PageRelatedLink = {
	/** Stable key for keyed each blocks, e.g. the object ID. */
	key: string;
	/** Singular object kind, sentence case: "Incident", "Situation". */
	kind: string;
	icon: Component;
	label: string;
	path: ResolvedPathname;
	status?: StatusPresentation;
};

export type PageDescriptor = {
	title: string;
	/** The page object's reference, such as INC-12. Shown before the title. */
	reference?: string;
	/** The page object's primary status. Rendered once, in the header. */
	status?: StatusPresentation;
	parents?: readonly PageBreadcrumb[];
	/** Objects this page's object is linked to (situation ↔ incident). */
	related?: readonly PageRelatedLink[];
	/**
	 * When true, the view renders its own <h1> in content and the header's current
	 * breadcrumb is a non-heading element. Default false (header crumb is the <h1>).
	 */
	contentHeading?: boolean;
	pageActions?: Snippet;
};

export class AppShellController {
	private session = useUserSessionState();
	private preferences = useUserPreferences();
	private resetFailedView?: () => void;

	constructor() {
		watch(
			() => page.url.pathname,
			() => {
				const reset = this.resetFailedView;
				this.resetFailedView = undefined;
				reset?.();
			},
			{ lazy: true }
		);
	}

	ready = $derived.by(() => this.session.ready && this.preferences.ready);
	isSetup = $derived.by(() => this.session.isSetup);

	childSidebar = $state.raw<AppSidebarModel>();

	featureRail = $state(false);
	private featureRailOwner?: object;

	// PersistedState reads storage in its constructor, so the first render already has the stored state.
	sidebarCollapsed = new PersistedState("rezible.sidebar.collapsed", false);

	toggleSidebar = () => {
		this.sidebarCollapsed.current = !this.sidebarCollapsed.current;
	};

	pageDescriptor = $state.raw<PageDescriptor>();
	private pageDescriptorOwner?: object;

	documentTitle = $derived.by(() => {
		const descriptor = this.pageDescriptor;
		if (!descriptor) {
			return "Rezible";
		}
		if (descriptor.reference) {
			return `Rezible - ${descriptor.reference} · ${descriptor.title}`;
		}
		return `Rezible - ${descriptor.title}`;
	});

	/** Reports a view that failed to render; leaving its path resets it. */
	onViewError = (error: unknown, reset: () => void) => {
		reportViewError(error);
		this.resetFailedView = reset;
	};

	registerPageDescriptor(fn: Getter<PageDescriptor>) {
		const owner = {};
		this.pageDescriptorOwner = owner;
		this.pageDescriptor = fn();

		watch(fn, (descriptor) => {
			if (this.pageDescriptorOwner === owner) {
				this.pageDescriptor = descriptor;
			}
		});

		onDestroy(() => {
			if (this.pageDescriptorOwner === owner) {
				this.pageDescriptor = undefined;
				this.pageDescriptorOwner = undefined;
			}
		});
	}

	setChildSidebar(model: AppSidebarModel) {
		this.childSidebar = model;
	}

	clearChildSidebar() {
		this.childSidebar = undefined;
	}

	registerFeatureRail() {
		const owner = {};
		this.featureRailOwner = owner;
		this.featureRail = true;
		onDestroy(() => {
			if (this.featureRailOwner === owner) {
				this.featureRail = false;
				this.featureRailOwner = undefined;
			}
		});
	}
}

const ctx = new Context<AppShellController>("AppShellController");
export const initAppShell = () => ctx.set(new AppShellController());
export const useAppShell = () => ctx.get();

export const registerPageDescriptor = (getDescriptor: Getter<PageDescriptor>) => {
	useAppShell().registerPageDescriptor(getDescriptor);
};
