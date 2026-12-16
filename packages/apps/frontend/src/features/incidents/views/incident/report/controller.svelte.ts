import type { Editor } from "@tiptap/core";
import { Context } from "runed";
import type { RetrospectiveReportSection } from "$lib/api";
import { useIncidentView } from "../controller.svelte";
import { useIncidentCollaboration } from "../collaboration.svelte";

const sectionPrompts: Record<string, string> = {
	summary: "Summarise what happened and how it was resolved…",
	"customer-impact": "Describe what customers saw and for how long…",
	background: "Explain the context a reader needs to follow this incident…",
	lessons: "Note what the team learned and what should change…",
};

/** The muted prompt shown in an empty report section that the reader can edit. */
export function reportSectionPrompt(section: RetrospectiveReportSection) {
	const description = section.description.trim();
	if (description) {
		return description;
	}
	return sectionPrompts[section.field] ?? `Write the ${section.title.toLowerCase()}…`;
}

export const emptyReadOnlySectionText = "Nothing written yet.";

export class IncidentReportController {
	viewController = useIncidentView();
	retrospectiveId = $derived(this.viewController.retrospectiveId);
	retrospective = $derived(this.viewController.retrospective);
	sections = $derived(this.retrospective?.attributes.reportSections ?? []);

	documentAccess = $derived(this.viewController.documentAccess);
	canView = $derived(this.documentAccess?.canView ?? false);
	canEdit = $derived(this.documentAccess?.canEdit ?? false);
	/** The review, draft, follow-up and section links accompany a report the person can open. */
	showsDetails = $derived(Boolean(this.retrospective) && this.canView);

	editMode = $state(false);
	toggleEdit = () => {
		if (this.canEdit) this.editMode = !this.editMode;
	};

	private collab = useIncidentCollaboration();
	private editors = $state.raw<Record<string, Editor>>({});
	/** Whether text can be inserted into the report now: it is connected and editable. */
	canInsert = $derived(this.canEdit && this.collab.canEdit && this.collab.initialSynced);

	registerEditor = (field: string, editor?: Editor) => {
		const editors = { ...this.editors };
		if (editor) {
			editors[field] = editor;
		} else {
			delete editors[field];
		}
		this.editors = editors;
	};

	hasSection = (field: string) => {
		return this.editors[field] !== undefined;
	};

	/** Appends the HTML to the end of the section, as the person's own edit of the report. */
	insertIntoSection = (field: string, html: string) => {
		const editor = this.editors[field];
		if (!this.canInsert || !editor || editor.isDestroyed) {
			return;
		}
		editor.chain().focus("end").insertContent(html).run();
		document.getElementById(field)?.scrollIntoView({ block: "nearest" });
	};
}

const ctx = new Context<IncidentReportController>("IncidentReportController");
export const initIncidentReportController = () => ctx.set(new IncidentReportController());
export const useIncidentReportController = () => ctx.get();
