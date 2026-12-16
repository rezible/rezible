import type { JourneyPlan } from "../types";

export default {
	description:
		"Walk all design-system sections (Foundations, Controls, Content, Overlays and Templates) in light and dark themes at 1440x900 and 1024x768, plus Templates at 390x844, exercising expansion, keyboard focus, open controls and form validation.",
	prerequisites: ["Running dev stack with `just dev demo`."],
	viewport: {
		width: 1440,
		height: 900,
	},
	steps: [
		// 1440x900 — Light theme across all five sections + Templates tabs & interactions
		{ action: "navigate", path: "/dev/design-system" },
		{ action: "waitFor", selector: "#design-system-theme-light", state: "visible" },
		{ action: "click", selector: "#design-system-theme-light" },
		{ action: "waitFor", selector: "html.dark", state: "absent" },
		{
			action: "screenshot",
			name: "01-foundations-1440-light",
			caption: "Foundations at 1440x900 (light).",
		},

		{ action: "click", selector: 'a[href="/dev/design-system/controls"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/controls"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "02-controls-1440-light", caption: "Controls at 1440x900 (light)." },

		{ action: "click", selector: 'a[href="/dev/design-system/content"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/content"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "03-content-1440-light", caption: "Content at 1440x900 (light)." },

		{ action: "click", selector: 'a[href="/dev/design-system/overlays"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/overlays"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "04-overlays-1440-light", caption: "Overlays at 1440x900 (light)." },

		{ action: "click", selector: 'a[href="/dev/design-system/templates"]' },
		{ action: "waitFor", selector: "#template-tab-list", state: "visible" },
		{
			action: "screenshot",
			name: "05-templates-list-1440-light",
			caption: "Templates list at 1440x900 (light).",
		},

		// Exercise open filter control, keyboard focus and expandable event row
		{ action: "click", selector: "#template-list-status" },
		{ action: "waitFor", selector: '[role="option"][data-value="degraded"]', state: "visible" },
		{
			action: "screenshot",
			name: "06-templates-list-filter-open",
			caption: "Templates list with Status filter menu open.",
		},
		{ action: "press", key: "Escape" },
		{ action: "waitFor", selector: '[role="option"][data-value="degraded"]', state: "absent" },

		{ action: "click", selector: "#template-list-search" },
		{ action: "press", key: "Tab" },
		{ action: "press", key: "Tab" },
		{ action: "press", key: "Tab" },
		{
			action: "waitFor",
			selector: "#template-list a[data-row-link]:focus-visible",
			state: "visible",
		},
		{
			action: "screenshot",
			name: "07-templates-list-keyboard-focus",
			caption: "Keyboard focus ring on first navigational row in Templates.",
		},

		{ action: "scrollTo", selector: '#template-list [data-slot="event-row"]:first-child' },
		{
			action: "click",
			selector: '#template-list [data-slot="event-row"]:first-child button[aria-expanded="false"]',
		},
		{
			action: "waitFor",
			selector: '#template-list [data-slot="event-row"]:first-child button[aria-expanded="true"]',
			state: "visible",
		},
		{
			action: "screenshot",
			name: "08-templates-list-expanded-event",
			caption: "Templates list with expandable event row open and catalogue entities below.",
		},

		// Detail tab
		{ action: "click", selector: "#template-tab-detail" },
		{ action: "waitFor", selector: "#template-detail", state: "visible" },
		{
			action: "screenshot",
			name: "09-templates-detail-1440-light",
			caption: "Templates detail at 1440x900 (light).",
		},

		// Form tab + validation + custom select
		{ action: "click", selector: "#template-tab-form" },
		{ action: "waitFor", selector: "#template-form", state: "visible" },
		{ action: "click", selector: '#template-form button[type="submit"]' },
		{ action: "waitFor", selector: "#template-form-owner-error", state: "visible" },
		{ action: "click", selector: "#template-form-severity" },
		{ action: "waitFor", selector: '[role="option"][data-value="sev1"]', state: "visible" },
		{
			action: "screenshot",
			name: "10-templates-form-1440-light",
			caption: "Templates form with validation feedback and custom severity select open (light).",
		},
		{ action: "press", key: "Escape" },
		{ action: "waitFor", selector: '[role="option"][data-value="sev1"]', state: "absent" },

		// States tab
		{ action: "click", selector: "#template-tab-states" },
		{ action: "waitFor", selector: "#template-states", state: "visible" },
		{
			action: "screenshot",
			name: "11-templates-states-1440-light",
			caption: "Templates loading, error, empty and narrow states (light).",
		},

		// 1440x900 — Dark theme across all five sections + Templates tabs
		{ action: "click", selector: "#design-system-theme-dark" },
		{ action: "waitFor", selector: "html.dark", state: "visible" },
		{
			action: "screenshot",
			name: "12-templates-states-1440-dark",
			caption: "Templates states at 1440x900 (dark).",
		},
		{ action: "click", selector: "#template-tab-form" },
		{ action: "waitFor", selector: "#template-form", state: "visible" },
		{
			action: "screenshot",
			name: "13-templates-form-1440-dark",
			caption: "Templates form at 1440x900 (dark).",
		},
		{ action: "click", selector: "#template-tab-detail" },
		{ action: "waitFor", selector: "#template-detail", state: "visible" },
		{
			action: "screenshot",
			name: "14-templates-detail-1440-dark",
			caption: "Templates detail at 1440x900 (dark).",
		},
		{ action: "click", selector: "#template-tab-list" },
		{ action: "waitFor", selector: "#template-list", state: "visible" },
		{
			action: "screenshot",
			name: "15-templates-list-1440-dark",
			caption: "Templates list at 1440x900 (dark).",
		},

		{ action: "click", selector: 'a[href="/dev/design-system"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system"][aria-current="page"]',
			state: "visible",
		},
		{ action: "waitFor", selector: "html.dark", state: "visible" },
		{
			action: "screenshot",
			name: "16-foundations-1440-dark",
			caption: "Foundations at 1440x900 (dark).",
		},
		{ action: "click", selector: 'a[href="/dev/design-system/controls"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/controls"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "17-controls-1440-dark", caption: "Controls at 1440x900 (dark)." },
		{ action: "click", selector: 'a[href="/dev/design-system/content"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/content"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "18-content-1440-dark", caption: "Content at 1440x900 (dark)." },
		{ action: "click", selector: 'a[href="/dev/design-system/overlays"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/overlays"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "19-overlays-1440-dark", caption: "Overlays at 1440x900 (dark)." },

		// 1024x768 — Dark then Light across all five sections
		{ action: "resize", width: 1024, height: 768 },
		{ action: "click", selector: 'a[href="/dev/design-system"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system"][aria-current="page"]',
			state: "visible",
		},
		{ action: "waitFor", selector: "html.dark", state: "visible" },
		{
			action: "screenshot",
			name: "20-foundations-1024-dark",
			caption: "Foundations at 1024x768 (dark).",
		},
		{ action: "click", selector: 'a[href="/dev/design-system/controls"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/controls"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "21-controls-1024-dark", caption: "Controls at 1024x768 (dark)." },
		{ action: "click", selector: 'a[href="/dev/design-system/content"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/content"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "22-content-1024-dark", caption: "Content at 1024x768 (dark)." },
		{ action: "click", selector: 'a[href="/dev/design-system/overlays"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/overlays"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "23-overlays-1024-dark", caption: "Overlays at 1024x768 (dark)." },
		{ action: "click", selector: 'a[href="/dev/design-system/templates"]' },
		{ action: "waitFor", selector: "#template-tab-list", state: "visible" },
		{ action: "screenshot", name: "24-templates-1024-dark", caption: "Templates at 1024x768 (dark)." },

		{ action: "click", selector: "#design-system-theme-light" },
		{ action: "waitFor", selector: "html.dark", state: "absent" },
		{ action: "screenshot", name: "25-templates-1024-light", caption: "Templates at 1024x768 (light)." },
		{ action: "click", selector: 'a[href="/dev/design-system"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system"][aria-current="page"]',
			state: "visible",
		},
		{
			action: "screenshot",
			name: "26-foundations-1024-light",
			caption: "Foundations at 1024x768 (light).",
		},
		{ action: "click", selector: 'a[href="/dev/design-system/controls"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/controls"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "27-controls-1024-light", caption: "Controls at 1024x768 (light)." },
		{ action: "click", selector: 'a[href="/dev/design-system/content"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/content"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "28-content-1024-light", caption: "Content at 1024x768 (light)." },
		{ action: "click", selector: 'a[href="/dev/design-system/overlays"]' },
		{
			action: "waitFor",
			selector: 'a[href="/dev/design-system/overlays"][aria-current="page"]',
			state: "visible",
		},
		{ action: "screenshot", name: "29-overlays-1024-light", caption: "Overlays at 1024x768 (light)." },

		// 390x844 — Representative list, detail and form examples in light and dark themes
		{ action: "resize", width: 390, height: 844 },
		{ action: "click", selector: 'a[href="/dev/design-system/templates"]' },
		{ action: "waitFor", selector: "#template-tab-list", state: "visible" },
		{
			action: "screenshot",
			name: "30-templates-list-390-light",
			caption: "Templates list at 390x844 (light).",
		},
		{ action: "click", selector: "#template-tab-detail" },
		{ action: "waitFor", selector: "#template-detail", state: "visible" },
		{
			action: "screenshot",
			name: "31-templates-detail-390-light",
			caption: "Templates detail at 390x844 (light).",
		},
		{ action: "click", selector: "#template-tab-form" },
		{ action: "waitFor", selector: "#template-form", state: "visible" },
		{
			action: "screenshot",
			name: "32-templates-form-390-light",
			caption: "Templates form at 390x844 (light).",
		},

		{ action: "click", selector: "#design-system-theme-dark" },
		{ action: "waitFor", selector: "html.dark", state: "visible" },
		{
			action: "screenshot",
			name: "33-templates-form-390-dark",
			caption: "Templates form at 390x844 (dark).",
		},
		{ action: "click", selector: "#template-tab-detail" },
		{ action: "waitFor", selector: "#template-detail", state: "visible" },
		{
			action: "screenshot",
			name: "34-templates-detail-390-dark",
			caption: "Templates detail at 390x844 (dark).",
		},
		{ action: "click", selector: "#template-tab-list" },
		{ action: "waitFor", selector: "#template-list", state: "visible" },
		{
			action: "screenshot",
			name: "35-templates-list-390-dark",
			caption: "Templates list at 390x844 (dark).",
		},

		// Restore system theme
		{ action: "click", selector: "#design-system-theme-system" },
	],
} satisfies JourneyPlan;
