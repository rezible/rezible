export interface FocusableElement {
	focus(options?: FocusOptions): void;
}

export interface FocusHost {
	/** The focused element, or null when focus has dropped to the document body. */
	getActiveElement(): FocusableElement | null;
	onUserInteraction(callback: () => void): () => void;
}

type PendingNavigation = {
	pathname: string;
	fallback: FocusableElement;
};

/**
 * Coordinates post-navigation focus between the shell header heading, a stable frame fallback,
 * and a destination content heading (`PageHeading`) that may mount immediately or after data loads.
 */
export class NavigationFocusCoordinator {
	private frameFallback: FocusableElement | null = null;
	private headerHeading: FocusableElement | null = null;
	private contentHeading: FocusableElement | null = null;
	private pending: PendingNavigation | null = null;
	private detachInteractionListeners: (() => void) | null = null;

	constructor(private readonly host: FocusHost) {}

	setFrameFallback(element: FocusableElement | null) {
		this.frameFallback = element;
	}

	setHeaderHeading(element: FocusableElement | null) {
		this.headerHeading = element;
	}

	/**
	 * Called synchronously before the header heading leaves the DOM. If focus was on it for a
	 * pending navigation, transfer focus to the stable page frame so focus does not drop to body.
	 */
	beforeHeaderHeadingUnmount(element: FocusableElement) {
		if (this.headerHeading === element) {
			this.headerHeading = null;
		}
		if (!this.pending || !this.frameFallback) {
			return;
		}
		const active = this.host.getActiveElement();
		const focusOnHeading = active === element;
		const focusLost = active === null;
		if (!focusOnHeading && !focusLost) {
			return;
		}
		this.pending.fallback = this.frameFallback;
		this.frameFallback.focus({ preventScroll: true });
	}

	registerContentHeading(element: FocusableElement, currentPathname: string) {
		this.contentHeading = element;
		if (!this.pending || this.pending.pathname !== currentPathname) {
			return;
		}

		const active = this.host.getActiveElement();
		const stillOnFallback = active === this.pending.fallback || active === this.frameFallback;
		const focusLost = active === null;
		this.clearPending();
		if (stillOnFallback || focusLost) {
			element.focus();
		}
	}

	unregisterContentHeading(element: FocusableElement) {
		if (this.contentHeading === element) {
			this.contentHeading = null;
		}
	}

	onNavigate(fromPathname: string | undefined, toPathname: string | undefined) {
		if (!fromPathname || !toPathname || fromPathname === toPathname) {
			return;
		}

		this.clearPending();

		if (this.contentHeading) {
			this.contentHeading.focus();
			return;
		}

		const fallback = this.headerHeading ?? this.frameFallback;
		if (!fallback) {
			return;
		}

		fallback.focus({ preventScroll: fallback === this.frameFallback });
		this.pending = { pathname: toPathname, fallback };
		this.detachInteractionListeners = this.host.onUserInteraction(() => {
			this.clearPending();
		});
	}

	isAllowedFocusTarget(target: FocusableElement | null): boolean {
		if (!target) {
			return false;
		}
		return (
			target === this.headerHeading ||
			target === this.frameFallback ||
			target === this.contentHeading ||
			target === this.pending?.fallback
		);
	}

	clearPending() {
		this.pending = null;
		const detach = this.detachInteractionListeners;
		this.detachInteractionListeners = null;
		detach?.();
	}
}

export function createBrowserFocusHost(
	isAllowedTarget: (target: FocusableElement | null) => boolean
): FocusHost {
	return {
		getActiveElement() {
			if (typeof document === "undefined") {
				return null;
			}
			const active = document.activeElement;
			if (!active || active === document.body) {
				return null;
			}
			if (active instanceof HTMLElement || active instanceof SVGElement) {
				return active;
			}
			return null;
		},
		onUserInteraction(callback) {
			if (typeof window === "undefined") {
				return () => {};
			}
			const cancel = () => {
				callback();
			};
			const onFocusIn = (event: FocusEvent) => {
				const target = event.target as FocusableElement | null;
				if (!isAllowedTarget(target)) {
					callback();
				}
			};
			window.addEventListener("pointerdown", cancel, { capture: true });
			window.addEventListener("keydown", cancel, { capture: true });
			window.addEventListener("focusin", onFocusIn, { capture: true });
			return () => {
				window.removeEventListener("pointerdown", cancel, { capture: true });
				window.removeEventListener("keydown", cancel, { capture: true });
				window.removeEventListener("focusin", onFocusIn, { capture: true });
			};
		},
	};
}
