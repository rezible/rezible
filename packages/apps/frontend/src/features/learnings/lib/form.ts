import type { OperationalLearning, OperationalLearningContentAttributes } from "$lib/api";
import type { LearningKind } from "./learning";

/**
 * What a learning panel lists and writes learnings about.
 * A situation lists the learnings extracted from its outcomes, which extraction writes, so a situation panel only
 * confirms, replaces and retires them.
 */
export type LearningSubject =
	{ kind: "entity"; id: string } | { kind: "relationship"; id: string } | { kind: "situation"; id: string };

/** A subject new learnings can be written about. */
type WritableSubject = Exclude<LearningSubject, { kind: "situation" }>;

export function canWriteAbout(subject: LearningSubject): subject is WritableSubject {
	return subject.kind !== "situation";
}

export type LearningForm = {
	kind: LearningKind;
	body: string;
	/** Empty applies the learning in every environment. */
	environmentId: string;
	applicabilityConditions: string;
};

type LearningScope = Pick<OperationalLearningContentAttributes, "subjects" | "playbookId">;

export function emptyLearningForm(): LearningForm {
	return { kind: "caveat", body: "", environmentId: "", applicabilityConditions: "" };
}

/** The form for superseding a learning, starting from its content. Its scope stays as it is. */
export function learningFormFromLearning(learning: OperationalLearning): LearningForm {
	const attributes = learning.attributes;
	return {
		kind: attributes.kind,
		body: attributes.body,
		environmentId: attributes.environment?.id ?? "",
		applicabilityConditions: attributes.applicabilityConditions ?? "",
	};
}

/** A new learning is about the subject. */
function newLearningScope(subject: WritableSubject): LearningScope {
	if (subject.kind === "relationship") {
		return { subjects: [{ knowledgeRelationshipId: subject.id }] };
	}
	return { subjects: [{ knowledgeEntityId: subject.id }] };
}

/** A replacement keeps the superseded learning's subjects and, for a procedure, playbook. */
function existingLearningScope(learning: OperationalLearning, form: LearningForm): LearningScope {
	const attributes = learning.attributes;
	const scope: LearningScope = {
		subjects: attributes.subjects.map((subject) => ({
			knowledgeEntityId: subject.knowledgeEntityId,
			knowledgeRelationshipId: subject.knowledgeRelationshipId,
		})),
	};
	if (form.kind === "procedure" && attributes.playbook) {
		scope.playbookId = attributes.playbook.id;
	}
	return scope;
}

/**
 * The content to write: a new learning about the subject, or, when superseding, a replacement of the learning
 * with its scope.
 */
export function contentFromForm(
	form: LearningForm,
	subject: LearningSubject | undefined,
	superseding: OperationalLearning | undefined
): OperationalLearningContentAttributes {
	let scope: LearningScope;
	if (superseding) {
		scope = existingLearningScope(superseding, form);
	} else {
		if (!subject || !canWriteAbout(subject)) {
			throw new Error("a situation's learnings are written by extraction");
		}
		scope = newLearningScope(subject);
	}
	const content: OperationalLearningContentAttributes = {
		kind: form.kind,
		body: form.body.trim(),
		applicabilityConditions: form.applicabilityConditions.trim(),
		...scope,
	};
	if (form.environmentId) {
		content.environmentId = form.environmentId;
	}
	return content;
}
