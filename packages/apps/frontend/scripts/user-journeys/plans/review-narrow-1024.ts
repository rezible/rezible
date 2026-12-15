import type { JourneyPlan } from "../types";

export default {
	description:
		"The System Map, events list, catalogue and a signal's detail at 1024 wide. Nothing is submitted.",
	prerequisites: ["Running dev stack with `just dev demo`."],
	viewport: {
		width: 1024,
		height: 768,
	},
	steps: [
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
		{ action: "screenshot", name: "01-system-map", caption: "System Map at 1024 wide." },
		{ action: "navigate", path: "/events" },
		{
			action: "waitFor",
			selector: '[data-slot="event-row"]:first-child button[aria-expanded="false"]',
			state: "visible",
		},
		{ action: "screenshot", name: "02-events", caption: "Events list at 1024 wide." },
		{ action: "navigate", path: "/system/catalogue" },
		{
			action: "waitFor",
			selector: 'section[aria-label="Catalogue entities"] ul.divide-y > li:first-child',
			state: "visible",
		},
		{ action: "screenshot", name: "03-catalogue", caption: "System catalogue at 1024 wide." },
		{ action: "navigate", path: "/signals" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/signals/"]',
			state: "visible",
		},
		{ action: "click", selector: 'ul > li:first-child a[data-row-link][href^="/signals/"]' },
		{ action: "waitFor", selector: "#scroll-body h1", state: "visible" },
		{ action: "screenshot", name: "04-signal", caption: "Signal overview at 1024 wide." },
	],
} satisfies JourneyPlan;
