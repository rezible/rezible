import type {
	InvestigationReport,
	InvestigationReportAttributes,
	SituationObservation,
	SituationObservationGroup,
	SituationObservationLink,
} from "$lib/api";
import type { StatusPresentation } from "$components/common/status-badge/status";
import { attentionStatus } from "$features/signals/lib/attention";
import { formatTime, type FormattedTime } from "$lib/time";
import { markdownSummary } from "$components/rich-text-view/markdown-summary";
import type { Component } from "svelte";
import RiAlarmWarningLine from "remixicon-svelte/icons/alarm-warning-line";
import RiPulseLine from "remixicon-svelte/icons/pulse-line";
import RiUserVoiceLine from "remixicon-svelte/icons/user-voice-line";

export type SourceRecord = {
	key: string;
	id: string;
	type: "Event" | "Alert episode" | "Watch finding" | "Person's report";
	title: string;
	source: string;
	time: FormattedTime;
	timeLabel: string;
	content: string;
	fields: { label: string; value: string }[];
	links: { label: string; href: string }[];
	eventId?: string;
	/** The page describing the observation's kind-specific detail; `observationLinkHref` resolves it. */
	detailLink?: { label: string; target: SituationObservationLink };
	/** Set for an alert episode, whose detail lists its firing windows. */
	alertEpisodeId?: string;
	/** A watch-only or join-only source's signal attention. */
	attention?: StatusPresentation;
};

export type SourceTarget =
	| { kind: "direct"; record: SourceRecord; observationGroupTitle: string }
	| { kind: "knowledgeEvidence"; id: string };

function observationLinkLabel(link: SituationObservationLink) {
	switch (link.kind) {
		case "alert_definition":
			return "Open signal";
		case "service":
			return "Open watches";
	}
}

function observationType(kind: SituationObservation["kind"]): SourceRecord["type"] {
	switch (kind) {
		case "alert_episode":
			return "Alert episode";
		case "watch_finding":
			return "Watch finding";
		case "human_report":
			return "Person's report";
	}
}

/** An observation's record, from what the situation states it is of. */
function observationSourceRecord(observation: SituationObservation): SourceRecord {
	const type = observationType(observation.kind);
	const record: SourceRecord = {
		key: `observation:${observation.id}`,
		id: observation.refId,
		type,
		title: observation.title,
		source: type,
		time: formatTime(observation.startedAt),
		timeLabel: "Started",
		content: observation.summary,
		fields: [],
		links: [],
		attention: attentionStatus(observation.source?.attention),
	};
	if (observation.kind === "alert_episode") {
		record.alertEpisodeId = observation.refId;
	}
	if (observation.link) {
		record.detailLink = { label: observationLinkLabel(observation.link), target: observation.link };
	}
	if (observation.matchExplanation) {
		record.fields.push({ label: "Attached because", value: observation.matchExplanation });
	}
	record.fields.push({ label: "Severity", value: observation.severity });
	return record;
}

/** "Alert episode" or "Event · datadog"; never repeats the type. */
export function sourceMeta(record: SourceRecord): string {
	if (record.source && record.source !== record.type) {
		return `${record.type} · ${record.source}`;
	}
	return record.type;
}

export function sourceIcon(record: SourceRecord): Component {
	if (record.type === "Event") {
		return RiPulseLine;
	}
	if (record.type === "Person's report") {
		return RiUserVoiceLine;
	}
	return RiAlarmWarningLine;
}

const UNGROUPED_OBSERVATIONS_TITLE = "Ungrouped observations";

/** Groups with their records. Ungrouped observations come first, as a group of their own. */
export function observationGroups(observations: SituationObservation[], groups: SituationObservationGroup[]) {
	const records = (groupId: string | undefined) =>
		observations
			.filter((observation) => observation.observationGroupId === groupId)
			.map((observation) => observationSourceRecord(observation));
	const grouped = groups.map((group) => ({
		id: group.id,
		title: group.attributes.title,
		body: group.attributes.body,
		records: records(group.id),
	}));
	const ungrouped = records(undefined);
	if (!ungrouped.length) {
		return grouped;
	}
	return [
		{ id: "ungrouped", title: UNGROUPED_OBSERVATIONS_TITLE, body: undefined, records: ungrouped },
		...grouped,
	];
}

export const SITUATION_POLL_INTERVAL_MS = 30_000;

/** One- or two-sentence conclusion for lists, cards and headers. */
export function reportSummary(report: InvestigationReportAttributes): string | undefined {
	const summary = report.summary.trim();
	if (summary) {
		return summary;
	}
	return markdownSummary(report.text);
}

export type ReportState =
	| { kind: "loading" }
	| { kind: "none" }
	| { kind: "unavailable" }
	| { kind: "error" }
	| {
			kind: "published";
			attributes: InvestigationReportAttributes;
			summary: string | undefined;
			provisional: boolean;
			refreshFailed: boolean;
	  };

/** A report is provisional unless the turn that published it completed. */
export function isProvisionalReport(report: InvestigationReportAttributes) {
	return report.provisional || report.turnStatus !== "completed";
}

export type SituationConclusion = { kind: "loading" } | { kind: "none" } | { kind: "text"; text: string };

type ReportQueryState = {
	isPending: boolean;
	isError: boolean;
	/** A null report means none has been published. */
	data?: { data: InvestigationReport | null };
};

/** Maps a report query (or its absence, when there is no investigation) to a conclusion. */
export function situationConclusion(reportQuery: ReportQueryState | undefined): SituationConclusion {
	if (!reportQuery) {
		return { kind: "none" };
	}

	const report = reportQuery.data?.data;
	if (report) {
		const text = reportSummary(report.attributes);
		if (text) {
			return { kind: "text", text };
		}
		return { kind: "none" };
	}

	if (reportQuery.isPending) {
		return { kind: "loading" };
	}

	return { kind: "none" };
}

export function isDefinitiveUnavailableError(error?: { status?: number } | null) {
	return [401, 403, 404].includes(error?.status ?? 0);
}
