import type { JourneyPlan } from "../types";

export default {
	description: "Inspect the system catalogue and zero-result filtering.",
	prerequisites: ["Running dev stack with `just dev demo`. No valid forms are submitted."],
	viewport: {
		width: 1440,
		height: 900,
	},
	steps: [
		{
			action: "navigate",
			path: "/system/catalogue",
		},
		{
			action: "waitFor",
			selector: "#catalogue-search",
			state: "visible",
		},
		{
			action: "waitFor",
			selector: 'section[aria-label="Results"] [data-slot="row-list"] > li:first-child',
			state: "visible",
		},
		{
			action: "screenshot",
			name: "01-catalogue",
			caption: "System catalogue entities.",
		},
		{
			action: "fill",
			selector: "#catalogue-search",
			value: "REVIEW-no-such-service-987654",
		},
		{
			action: "waitFor",
			selector: 'section[aria-label="Results"] [data-slot="row-list"]',
			state: "absent",
		},
		{
			action: "screenshot",
			name: "02-no-results",
			caption: "Catalogue after filtering removes every entity row.",
		},
		{
			action: "fill",
			selector: "#catalogue-search",
			value: "",
		},
	],
} satisfies JourneyPlan;
