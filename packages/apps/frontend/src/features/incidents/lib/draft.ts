import type {
	RetrospectiveDraftAttributes,
	RetrospectiveDraftBlock,
	RetrospectiveReportSection,
} from "$lib/api";

/** Whether a takeaway can still be confirmed: once confirmed, or once the review is closed, it can't. */
export type TakeawayState = "confirmable" | "confirmed" | "frozen";

export type DraftTakeaway = {
	learningId: string;
	body: string;
	state: TakeawayState;
	confirmedBy?: string;
};

export type DraftBlockRow = {
	key: string;
	kind: RetrospectiveDraftBlock["kind"];
	title: string;
	lines: string[];
	/** The report section the block suggests inserting into. */
	section: string;
	sectionTitle: string;
	citationCount: number;
	takeaway?: DraftTakeaway;
};

/** The draft's blocks for display, with each takeaway's state. Frozen is whether the review is known closed. */
export function draftRows(
	draft: RetrospectiveDraftAttributes,
	sections: RetrospectiveReportSection[],
	frozen: boolean
): DraftBlockRow[] {
	const sectionTitles = new Map(sections.map((section) => [section.field, section.title]));
	const confirmedBy = new Map<string, string>();
	for (const confirmed of draft.confirmedTakeaways) {
		confirmedBy.set(confirmed.learningId, confirmed.confirmedBy.attributes?.name ?? "A member");
	}
	return draft.blocks.map((block, index) => {
		const row: DraftBlockRow = {
			key: `${index}-${block.kind}`,
			kind: block.kind,
			title: block.title,
			lines: block.lines,
			section: block.section,
			sectionTitle: sectionTitles.get(block.section) ?? block.section,
			citationCount: block.citations.length,
		};
		if (block.kind === "takeaway" && block.learningId) {
			row.takeaway = takeaway(block.learningId, block.lines[0] ?? "", confirmedBy, frozen);
		}
		return row;
	});
}

function takeaway(
	learningId: string,
	body: string,
	confirmedBy: Map<string, string>,
	frozen: boolean
): DraftTakeaway {
	const confirmer = confirmedBy.get(learningId);
	if (confirmer !== undefined) {
		return { learningId, body, state: "confirmed", confirmedBy: confirmer };
	}
	if (frozen) {
		return { learningId, body, state: "frozen" };
	}
	return { learningId, body, state: "confirmable" };
}

const escapeHtml = (text: string) =>
	text.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");

/** The HTML a block inserts into the report: its title, then its lines as a list. A takeaway is its text. */
export function draftBlockHtml(block: Pick<RetrospectiveDraftBlock, "kind" | "title" | "lines">): string {
	if (block.kind === "takeaway") {
		return block.lines.map((line) => `<p>${escapeHtml(line)}</p>`).join("");
	}
	const items = block.lines.map((line) => `<li><p>${escapeHtml(line)}</p></li>`).join("");
	return `<p><strong>${escapeHtml(block.title)}</strong></p><ul>${items}</ul>`;
}
