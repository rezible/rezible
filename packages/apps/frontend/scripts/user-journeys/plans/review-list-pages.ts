import type { JourneyPlan } from "../types";

export default {
	description:
		"Walk Home and the incidents, situations, signals and events lists: filter card dropdowns, result counts, shared rows, pager placement, filtering, the event kind multi-select, and the narrow-screen filter sheet.",
	prerequisites: ["Running dev stack with `just dev demo`. No forms are submitted."],
	viewport: { width: 1440, height: 900 },
	steps: [
		{ action: "navigate", path: "/" },
		{ action: "waitFor", selector: "#home-incidents", state: "visible" },
		{ action: "waitFor", selector: '[aria-label="Loading active incidents"]', state: "absent" },
		{ action: "waitFor", selector: '[aria-label="Loading raised situations"]', state: "absent" },
		{ action: "screenshot", name: "01-home", caption: "Home sections using the shared row." },

		{ action: "navigate", path: "/incidents" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/incidents/"]',
			state: "visible",
		},
		{
			action: "screenshot",
			name: "02-incidents",
			caption: "Incidents with the filter card and result count.",
		},
		{ action: "click", selector: "#incident-status-filter" },
		{ action: "waitFor", selector: '[role="option"][data-value="active"]', state: "visible" },
		{ action: "screenshot", name: "03-incidents-status-menu", caption: "Status dropdown with counts." },
		{ action: "click", selector: '[role="option"][data-value="active"]' },
		{
			action: "waitFor",
			selector: '#incident-status-filter[aria-label="Status: Active"]',
			state: "visible",
		},
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/incidents/"]',
			state: "absent",
		},
		{
			action: "screenshot",
			name: "04-incidents-active",
			caption: "Incidents filtered to active; the demo seeds only resolved incidents.",
		},

		{ action: "navigate", path: "/situations" },
		{
			action: "waitFor",
			selector: '#situation-status-filter[aria-label="Status: Raised"]',
			state: "visible",
		},
		{ action: "waitFor", selector: '[aria-label="Loading situations"]', state: "absent" },
		{ action: "screenshot", name: "05-situations", caption: "Situations, raised status." },
		{ action: "click", selector: "#situation-status-filter" },
		{ action: "click", selector: '[role="option"][data-value="watching"]' },
		{
			action: "waitFor",
			selector: '#situation-status-filter[aria-label="Status: Watching"]',
			state: "visible",
		},
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/situations/"]',
			state: "absent",
		},
		{ action: "screenshot", name: "06-situations-watching", caption: "Situations, watching status." },

		{ action: "navigate", path: "/signals" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/signals/"]',
			state: "visible",
		},
		{ action: "screenshot", name: "07-signals", caption: "Signals with search and attention filters." },
		{ action: "fill", selector: 'input[type="search"]', value: "zzzz-no-match" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/signals/"]',
			state: "absent",
		},
		{ action: "screenshot", name: "08-signals-empty", caption: "Signals search with no match." },

		{ action: "navigate", path: "/events" },
		{ action: "waitFor", selector: '[data-slot="event-row"]:first-child', state: "visible" },
		{ action: "click", selector: "#event-kind-filter" },
		{ action: "waitFor", selector: '[role="group"][aria-label="Kind"]', state: "visible" },
		{ action: "click", selector: 'button[role="checkbox"][id$="-deployment"]' },
		{
			action: "waitFor",
			selector: '#event-kind-filter[aria-label="Kind: Deployment"]',
			state: "visible",
		},
		{ action: "click", selector: 'button[role="checkbox"][id$="-alert_instance"]' },
		{ action: "waitFor", selector: '#event-kind-filter[aria-label="Kind: 2 kinds"]', state: "visible" },
		{
			action: "screenshot",
			name: "09-events-kinds",
			caption: "Events filtered to two kinds through the kind multi-select.",
		},
		{ action: "press", key: "Escape" },
		{ action: "waitFor", selector: '[role="group"][aria-label="Kind"]', state: "absent" },

		{ action: "resize", width: 390, height: 844 },
		{ action: "navigate", path: "/incidents" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/incidents/"]',
			state: "visible",
		},
		{ action: "screenshot", name: "10-incidents-narrow", caption: "Incidents on a narrow screen." },
		{ action: "click", selector: 'main button[aria-haspopup="dialog"]' },
		{ action: "waitFor", selector: '[data-slot="sheet-content"]', state: "visible" },
		{ action: "screenshot", name: "11-filter-sheet", caption: "Filter sheet on a narrow screen." },
		{
			action: "fill",
			selector: '[data-slot="sheet-content"] input[type="search"]',
			value: "zzzz-no-match",
		},
		{
			action: "waitFor",
			selector: '[data-slot="sheet-content"] button[aria-label="Clear search"]',
			state: "visible",
		},
		{
			action: "screenshot",
			name: "12-filter-sheet-active",
			caption: "Filter sheet with an active filter.",
		},
	],
} satisfies JourneyPlan;
