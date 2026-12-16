import type { JourneyPlan } from "../types";

export default {
	description:
		"Situation brief below the fold, System Map, events list and 1024-wide Home and Signals; the map and events steps of review-menus-map-events without the incident detail page. Nothing is submitted.",
	prerequisites: ["Running dev stack in demo mode"],
	viewport: {
		width: 1440,
		height: 900,
	},
	steps: [
		{ action: "navigate", path: "/situations", query: { status: "all" } },
		{ action: "waitFor", selector: 'a[href^="/situations/"]', state: "visible" },
		{ action: "click", selector: 'a[href^="/situations/"]' },
		{ action: "waitFor", selector: "#checked-title", state: "visible" },
		{ action: "scrollTo", selector: "#checked-title" },
		{
			action: "screenshot",
			name: "04-brief-checked",
			caption: "Situation brief scrolled to What Rezible checked.",
		},
		{ action: "navigate", path: "/system" },
		{
			action: "waitFor",
			selector: 'section[aria-label="System map"]',
			state: "visible",
			timeoutMs: 20000,
		},
		{
			action: "waitFor",
			selector: 'section[aria-label="System map"] [role="status"][aria-live="polite"]',
			state: "absent",
			timeoutMs: 30000,
		},
		{ action: "screenshot", name: "05-system-map", caption: "System Map after layout finished." },
		{ action: "navigate", path: "/events" },
		{
			action: "waitFor",
			selector: '[data-slot="event-row"]:first-child button[aria-expanded="false"]',
			state: "visible",
		},
		{ action: "screenshot", name: "06-events", caption: "Events list." },
		{ action: "click", selector: '[data-slot="event-row"]:first-child button[aria-expanded="false"]' },
		{
			action: "waitFor",
			selector: '[data-slot="event-row"] button[aria-expanded="true"]',
			state: "visible",
		},
		{ action: "screenshot", name: "07-event-expanded", caption: "First event expanded in place." },
		{ action: "resize", width: 1024, height: 768 },
		{ action: "navigate", path: "/" },
		{ action: "waitFor", selector: "#home-situations", state: "visible" },
		{ action: "screenshot", name: "08-home-1024", caption: "Home at 1024 wide." },
		{ action: "navigate", path: "/signals" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/signals/"]',
			state: "visible",
		},
		{ action: "screenshot", name: "09-signals-1024", caption: "Signals list at 1024 wide." },
	],
} satisfies JourneyPlan;
