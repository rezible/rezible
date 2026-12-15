import type { JourneyPlan } from "../types";

export default {
	description:
		"Open a service's detail page from a situation brief, then a catalogue proposal's confirmation dialog, which is cancelled.",
	prerequisites: [
		"Running dev stack with `just dev demo`.",
		"The first situation's brief names at least one service.",
		"At least one proposed catalogue match is pending. The confirmation dialog is closed without confirming.",
	],
	viewport: {
		width: 1440,
		height: 900,
	},
	steps: [
		{ action: "navigate", path: "/situations" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/situations/"]',
			state: "visible",
		},
		{ action: "click", selector: 'ul > li:first-child a[data-row-link][href^="/situations/"]' },
		{
			action: "waitFor",
			selector: 'section[aria-labelledby="services-title"] li:first-child a[href^="/system/services/"]',
			state: "visible",
		},
		{
			action: "click",
			selector: 'section[aria-labelledby="services-title"] li:first-child a[href^="/system/services/"]',
		},
		{ action: "waitFor", selector: "#scroll-body h1", state: "visible" },
		{
			action: "screenshot",
			name: "01-service",
			caption: "Service detail, opened from a situation brief.",
		},
		{ action: "navigate", path: "/system/catalogue" },
		{
			action: "waitFor",
			selector:
				'section[aria-labelledby="proposed-matches-heading"] article:first-child [data-slot="card-footer"] > button:first-child',
			state: "visible",
		},
		{ action: "screenshot", name: "02-proposals", caption: "Catalogue with pending proposed matches." },
		{
			action: "click",
			selector:
				'section[aria-labelledby="proposed-matches-heading"] article:first-child [data-slot="card-footer"] > button:first-child',
		},
		{ action: "waitFor", selector: '[data-slot="alert-dialog-content"]', state: "visible" },
		{ action: "screenshot", name: "03-confirm-dialog", caption: "Confirm match dialog for a proposal." },
		{ action: "press", key: "Escape" },
		{ action: "waitFor", selector: '[data-slot="alert-dialog-content"]', state: "absent" },
	],
} satisfies JourneyPlan;
