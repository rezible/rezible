import { describe, expect, test } from "bun:test";
import { NavigationFocusCoordinator, type FocusableElement, type FocusHost } from "./navigation-focus";

function createTestHarness() {
	let activeElement: FocusableElement | null = null;
	let interactionCallback: (() => void) | null = null;
	let detachCount = 0;

	const makeElement = (name: string) => {
		const calls: (FocusOptions | undefined)[] = [];
		const element: FocusableElement & { name: string; calls: (FocusOptions | undefined)[] } = {
			name,
			calls,
			focus(options?: FocusOptions) {
				calls.push(options);
				activeElement = element;
			},
		};
		return element;
	};

	const host: FocusHost = {
		getActiveElement: () => activeElement,
		onUserInteraction: (callback) => {
			interactionCallback = callback;
			return () => {
				detachCount += 1;
				if (interactionCallback === callback) {
					interactionCallback = null;
				}
			};
		},
	};

	const coordinator = new NavigationFocusCoordinator(host);

	return {
		coordinator,
		makeElement,
		setActiveElement: (el: FocusableElement | null) => {
			activeElement = el;
		},
		getActiveElement: () => activeElement,
		triggerUserInteraction: () => {
			interactionCallback?.();
		},
		getDetachCount: () => detachCount,
	};
}

describe("NavigationFocusCoordinator", () => {
	test("leaves focus alone on initial load and same-path changes", () => {
		const h = createTestHarness();
		const header = h.makeElement("header");
		const existing = h.makeElement("existing");
		h.coordinator.setHeaderHeading(header);
		h.setActiveElement(existing);

		h.coordinator.onNavigate(undefined, "/situations/SIT-1");
		h.coordinator.onNavigate("/situations/SIT-1", "/situations/SIT-1");

		expect(h.getActiveElement()).toBe(existing);
		expect(header.calls).toHaveLength(0);
	});

	test("focuses mounted content heading immediately on pathname change", () => {
		const h = createTestHarness();
		const header = h.makeElement("header");
		const content = h.makeElement("content");
		h.coordinator.setHeaderHeading(header);
		h.coordinator.registerContentHeading(content, "/situations/SIT-1");

		h.coordinator.onNavigate("/situations", "/situations/SIT-1");

		expect(h.getActiveElement()).toBe(content);
		expect(header.calls).toHaveLength(0);
	});

	test("focuses header heading while loading, keeps stable frame target on swap, then focuses late content heading", () => {
		const h = createTestHarness();
		const frame = h.makeElement("frame");
		const header = h.makeElement("header");
		const content = h.makeElement("content");
		h.coordinator.setFrameFallback(frame);
		h.coordinator.setHeaderHeading(header);

		h.coordinator.onNavigate("/situations", "/situations/SIT-1");
		expect(h.getActiveElement()).toBe(header);

		h.coordinator.beforeHeaderHeadingUnmount(header);
		expect(h.getActiveElement()).toBe(frame);

		h.coordinator.registerContentHeading(content, "/situations/SIT-1");
		expect(h.getActiveElement()).toBe(content);
		expect(h.getDetachCount()).toBe(1);
	});

	test("reclaims focus for the content heading when the header heading's removal drops focus to the body", () => {
		const h = createTestHarness();
		const frame = h.makeElement("frame");
		const header = h.makeElement("header");
		const content = h.makeElement("content");
		h.coordinator.setFrameFallback(frame);
		h.coordinator.setHeaderHeading(header);

		h.coordinator.onNavigate("/situations", "/situations/SIT-1");
		h.setActiveElement(null);
		h.coordinator.beforeHeaderHeadingUnmount(header);
		expect(h.getActiveElement()).toBe(frame);

		h.setActiveElement(null);
		h.coordinator.registerContentHeading(content, "/situations/SIT-1");
		expect(h.getActiveElement()).toBe(content);
	});

	test("cancels pending handoff when user interacts while loading", () => {
		const h = createTestHarness();
		const frame = h.makeElement("frame");
		const header = h.makeElement("header");
		const otherControl = h.makeElement("other");
		const content = h.makeElement("content");
		h.coordinator.setFrameFallback(frame);
		h.coordinator.setHeaderHeading(header);

		h.coordinator.onNavigate("/situations", "/situations/SIT-1");
		expect(h.getActiveElement()).toBe(header);

		h.triggerUserInteraction();
		h.setActiveElement(otherControl);
		h.coordinator.beforeHeaderHeadingUnmount(header);
		h.coordinator.registerContentHeading(content, "/situations/SIT-1");

		expect(h.getActiveElement()).toBe(otherControl);
		expect(frame.calls).toHaveLength(0);
		expect(content.calls).toHaveLength(0);
	});

	test("cancels pending handoff if another navigation occurs before data resolves", () => {
		const h = createTestHarness();
		const frame = h.makeElement("frame");
		const header = h.makeElement("header");
		const lateContent = h.makeElement("late-content");
		h.coordinator.setFrameFallback(frame);
		h.coordinator.setHeaderHeading(header);

		h.coordinator.onNavigate("/situations", "/situations/SIT-1");
		h.coordinator.onNavigate("/situations/SIT-1", "/incidents");

		h.coordinator.registerContentHeading(lateContent, "/situations/SIT-1");
		expect(h.getActiveElement()).toBe(header);
		expect(lateContent.calls).toHaveLength(0);
	});

	test("keeps focus on header heading when load fails without mounting a content heading", () => {
		const h = createTestHarness();
		const frame = h.makeElement("frame");
		const header = h.makeElement("header");
		h.coordinator.setFrameFallback(frame);
		h.coordinator.setHeaderHeading(header);

		h.coordinator.onNavigate("/situations", "/situations/SIT-404");
		expect(h.getActiveElement()).toBe(header);
		expect(frame.calls).toHaveLength(0);
	});
});
