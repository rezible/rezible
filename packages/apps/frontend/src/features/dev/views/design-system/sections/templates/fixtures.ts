import RiAlertLine from "remixicon-svelte/icons/alert-line";
import RiCheckboxCircleLine from "remixicon-svelte/icons/checkbox-circle-line";
import RiEyeLine from "remixicon-svelte/icons/eye-line";
import RiInformationLine from "remixicon-svelte/icons/information-line";
import RiPauseCircleLine from "remixicon-svelte/icons/pause-circle-line";
import type { FilterOption } from "$components/forms/filter-select/FilterSelect.svelte";
import type { StatusPresentation } from "$components/common/status-badge/status";
import type { TimelineEntry } from "$components/common/timeline/Timeline.svelte";
import type { EventRowPresentation } from "$features/events/lib/presentation";

export type TemplateRowStatus = "degraded" | "watching" | "investigating" | "resolved" | "muted";
export type TemplateRowKind = "situation" | "incident";

export type TemplateNavRow = {
	id: string;
	reference: string;
	title: string;
	statusKey: TemplateRowStatus;
	kindKey: TemplateRowKind;
	status: StatusPresentation;
	updatedAt: string;
};

export type TemplateEntityFixture = {
	id: string;
	displayName: string;
	kind: string;
	sources: readonly string[];
	lastSeenAt: string;
	possibleMatch: boolean;
};

export const templateNow = Date.now();

const minutesAgo = (minutes: number) => new Date(templateNow - minutes * 60_000).toISOString();

export const statusFilterOptions: readonly FilterOption<"" | TemplateRowStatus>[] = [
	{ value: "", label: "All statuses" },
	{ value: "degraded", label: "Raised" },
	{ value: "watching", label: "Watching" },
	{ value: "investigating", label: "Investigating" },
	{ value: "resolved", label: "Resolved" },
	{ value: "muted", label: "Muted" },
];

export const kindFilterOptions: readonly FilterOption<TemplateRowKind>[] = [
	{ value: "situation", label: "Situation" },
	{ value: "incident", label: "Incident" },
];

export const templateNavRows: readonly TemplateNavRow[] = [
	{
		id: "row-1",
		reference: "SIT-412",
		title: "Checkout API 5xx errors and Redis pool exhaustion",
		statusKey: "degraded",
		kindKey: "situation",
		status: {
			label: "Raised",
			tone: "danger",
			icon: RiAlertLine,
			description: "Raised automatically from correlated alert and latency evidence.",
		},
		updatedAt: minutesAgo(12),
	},
	{
		id: "row-2",
		reference: "INC-86",
		title: "Webhook delivery delays for billing",
		statusKey: "watching",
		kindKey: "incident",
		status: {
			label: "Watching",
			tone: "warning",
			icon: RiEyeLine,
			description: "Mitigation applied; monitoring queue drain before closing.",
		},
		updatedAt: minutesAgo(38),
	},
	{
		id: "row-3",
		reference: "SIT-408",
		title: "Replication lag on analytics read replica",
		statusKey: "investigating",
		kindKey: "situation",
		status: {
			label: "Investigating",
			tone: "info",
			icon: RiInformationLine,
			description: "Investigation running against recent schema and batch job history.",
		},
		updatedAt: minutesAgo(75),
	},
	{
		id: "row-4",
		reference: "INC-84",
		title: "Edge TLS certificate renewal lag",
		statusKey: "resolved",
		kindKey: "incident",
		status: {
			label: "Resolved",
			tone: "success",
			icon: RiCheckboxCircleLine,
			description: "Resolved after certificate propagation verified.",
		},
		updatedAt: minutesAgo(240),
	},
	{
		id: "row-5",
		reference: "SIT-399",
		title: "Staging worker restarts during nightly fixture load",
		statusKey: "muted",
		kindKey: "situation",
		status: {
			label: "Muted",
			tone: "neutral",
			icon: RiPauseCircleLine,
			description: "Suppressed during scheduled nightly staging reset.",
		},
		updatedAt: minutesAgo(540),
	},
];

export const templateEventRow: EventRowPresentation = {
	id: "evt-template-1",
	title: "checkout-api v2.48.3 deployed to production",
	identifier: "deploy/checkout-api/sha-9f4c2b8a1d7e0c3a",
	kindLabel: "Deployment",
	occurredAt: minutesAgo(26),
	failed: false,
};

export const templateFailedEventRow: EventRowPresentation = {
	id: "evt-template-2",
	title: "Alertmanager webhook projection for pod-crash-loop-backoff",
	identifier: "evt/am-webhook/0193f8a4-7b2c-7d1e-9a40",
	kindLabel: "Alert",
	occurredAt: minutesAgo(22),
	failed: true,
};

export const templateEntities: readonly TemplateEntityFixture[] = [
	{
		id: "ent-1",
		displayName: "checkout-api",
		kind: "Service",
		sources: ["Kubernetes", "Prometheus", "GitHub"],
		lastSeenAt: minutesAgo(4),
		possibleMatch: true,
	},
	{
		id: "ent-2",
		displayName: "redis-sessions-primary",
		kind: "Datastore",
		sources: ["Alertmanager", "Terraform"],
		lastSeenAt: minutesAgo(9),
		possibleMatch: false,
	},
];

export const detailLifecycleStatus: StatusPresentation = {
	label: "Raised",
	tone: "danger",
	icon: RiAlertLine,
	description: "Raised automatically from correlated alert and latency evidence.",
};

export const detailOpenedAt = minutesAgo(260);
export const detailUpdatedAt = minutesAgo(12);
export const detailPublishedAt = minutesAgo(18);

export const detailSupportingEvidence = [
	{
		id: "ev-1",
		title: "redis-sessions connection pool saturation",
		summary: "Active connections reached 100% across 4 pods.",
		source: "Alertmanager",
		occurredAt: minutesAgo(22),
	},
	{
		id: "ev-2",
		title: "checkout-api v2.48.3 rollout",
		summary: "Config map update lowered maxPoolSize from 64 to 16.",
		source: "GitHub Actions",
		occurredAt: minutesAgo(26),
	},
] as const;

export const detailLinkedIncident = {
	id: "inc-87",
	reference: "INC-87",
	title: "Checkout latency incident",
	status: {
		label: "Watching",
		tone: "warning",
		icon: RiEyeLine,
	} satisfies StatusPresentation,
} as const;

export const detailTimeline: readonly TimelineEntry[] = [
	{
		key: "tl-1",
		at: detailPublishedAt,
		label: "Interpretation published",
	},
	{
		key: "tl-2",
		at: minutesAgo(22),
		label: "Situation raised",
	},
	{
		key: "tl-3",
		at: minutesAgo(26),
		label: "Deployment v2.48.3 completed",
	},
];

export const detailSeverityOptions = [
	{ value: "sev1", label: "SEV-1 · Critical", color: "#a53724" },
	{ value: "sev2", label: "SEV-2 · High", color: "#80520a" },
	{ value: "sev3", label: "SEV-3 · Moderate", color: "#315d70" },
	{ value: "sev4", label: "SEV-4 · Low", color: "#626a70" },
] as const;
