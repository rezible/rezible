import { resolve } from "$app/paths";
import type { InboxItem, InboxLearningConflict } from "$lib/api";
import type { StatusPresentation } from "$components/common/status-badge/status";
import { catalogueProposalPath } from "$features/system/lib/catalogue/links";

import RiAlarmWarningLine from "remixicon-svelte/icons/alarm-warning-line";
import RiFileTextLine from "remixicon-svelte/icons/file-text-line";
import RiGitMergeLine from "remixicon-svelte/icons/git-merge-line";
import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";

type InboxKind = InboxItem["attributes"]["kind"];

export type HomeInboxRow = {
	id: string;
	kind: StatusPresentation;
	title: string;
	reason: string;
	href: string;
	actionLabel: string;
	occurredAt: string;
};

const inboxKinds = {
	incident_role: { label: "Incident role", tone: "neutral", icon: RiAlarmWarningLine },
	review: { label: "Review", tone: "neutral", icon: RiFileTextLine },
	catalogue_match: { label: "Catalogue match", tone: "neutral", icon: RiGitMergeLine },
	learning_conflict: { label: "Learning conflict", tone: "neutral", icon: RiErrorWarningLine },
} satisfies Record<InboxKind, StatusPresentation>;

function incidentHref(ref: string, view?: "report") {
	return resolve("/incidents/[ref]/[[view=incidentView]]", { ref, view });
}

/** Joins names as prose: "A", "A and B", "A, B and C". */
function joinNames(names: string[]) {
	if (names.length <= 1) {
		return names.join("");
	}
	return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

function learningConflictReason(conflict: InboxLearningConflict) {
	const subjectName = conflict.subject?.name;
	let reason: string;
	if (conflict.flaggedByName) {
		reason = `${conflict.flaggedByName} flagged it as wrong or stale`;
	} else if (conflict.openContradictions === 1) {
		reason = "New evidence contradicts it";
	} else {
		reason = `${conflict.openContradictions} pieces of new evidence contradict it`;
	}
	if (subjectName) {
		return `${reason} · ${subjectName}`;
	}
	return reason;
}

type InboxContent = Pick<HomeInboxRow, "title" | "reason" | "href" | "actionLabel">;

function inboxContent(item: InboxItem): InboxContent | undefined {
	const attributes = item.attributes;

	if (attributes.kind === "incident_role" && attributes.incidentRole) {
		const role = attributes.incidentRole;
		return {
			title: role.incidentTitle,
			reason: `You are ${joinNames(role.roleNames)}`,
			href: incidentHref(role.incidentReference),
			actionLabel: "Open incident",
		};
	}
	if (attributes.kind === "review" && attributes.review) {
		const review = attributes.review;
		return {
			title: review.incidentTitle,
			reason: `${review.requesterName} asked you to review the report`,
			href: incidentHref(review.incidentReference, "report"),
			actionLabel: "Review",
		};
	}
	if (attributes.kind === "catalogue_match" && attributes.catalogueMatch) {
		const match = attributes.catalogueMatch;
		return {
			title: `${match.valueA} and ${match.valueB}`,
			reason: `May be the same ${match.kind}`,
			href: catalogueProposalPath(item.id),
			actionLabel: "Decide",
		};
	}
	if (attributes.kind === "learning_conflict" && attributes.learningConflict) {
		const conflict = attributes.learningConflict;
		return {
			title: conflict.learningBody,
			reason: learningConflictReason(conflict),
			href: resolve("/learnings/[id]", { id: conflict.learningId }),
			actionLabel: "Review",
		};
	}
	return undefined;
}

/** The row for an inbox item, or undefined when the item lacks the record its kind names. */
export function inboxRow(item: InboxItem): HomeInboxRow | undefined {
	const content = inboxContent(item);
	if (!content) {
		return undefined;
	}
	return {
		id: item.id,
		kind: inboxKinds[item.attributes.kind],
		occurredAt: item.attributes.occurredAt,
		...content,
	};
}
