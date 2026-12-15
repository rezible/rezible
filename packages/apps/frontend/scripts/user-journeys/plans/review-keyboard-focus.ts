import type { JourneyPlan } from "../types";

export default {
	description:
		"Move keyboard focus into the incidents list, then into and out of the declaration dialog. Nothing is submitted.",
	prerequisites: [
		"Running dev stack with `just dev demo`, with incident management on. The dialog is closed without submitting.",
	],
	viewport: {
		width: 1440,
		height: 900,
	},
	steps: [
		{ action: "navigate", path: "/incidents" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/incidents/"]',
			state: "visible",
		},
		// Clicking the filter card heading moves the sequential focus starting point there without
		// focusing it. Tab then passes search, status and severity before the first row.
		{ action: "click", selector: "aside h2" },
		{ action: "press", key: "Tab" },
		{ action: "press", key: "Tab" },
		{ action: "press", key: "Tab" },
		{ action: "press", key: "Tab" },
		{
			action: "waitFor",
			selector: 'ul > li:first-child a[data-row-link][href^="/incidents/"]:focus-visible',
			state: "visible",
		},
		{ action: "screenshot", name: "01-list-row-focus", caption: "First incident row focused by Tab." },
		{ action: "press", key: "Tab" },
		{
			action: "screenshot",
			name: "02-list-next-focus",
			caption: "Focus after one more Tab in the list.",
		},
		{ action: "click", selector: 'header button[data-slot="button"]:not([data-sidebar="trigger"])' },
		{ action: "waitFor", selector: '[role="dialog"] input[id$="-title"]', state: "visible" },
		{ action: "press", key: "Tab" },
		{
			action: "screenshot",
			name: "03-dialog-focus",
			caption: "Declaration dialog after one Tab from its initial focus.",
		},
		{ action: "press", key: "Escape" },
		{ action: "waitFor", selector: '[role="dialog"]', state: "absent" },
		{
			action: "screenshot",
			name: "04-dialog-closed-focus",
			caption: "Focus returned to the page after closing the dialog with Escape.",
		},
	],
} satisfies JourneyPlan;
