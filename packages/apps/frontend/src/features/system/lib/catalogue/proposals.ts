import type {
	KnowledgeGraphEntity,
	KnowledgeGraphEntityAlias,
	KnowledgeProposal,
	KnowledgeProposalDecision,
	KnowledgeProposalEvidence,
	KnowledgeProposalImplication,
	KnowledgeProposalMergeImpact,
	KnowledgeProposalValue,
} from "$lib/api";
import { formatTime } from "$lib/time";
import { entityKindLabel } from "$features/system/lib/system-map/labels";

export type ProposalAction = "confirm" | "reject";

export type ProposalStatusView = {
	label: string;
	tone: "pending" | "rejected" | "confirmed";
	actions: ProposalAction[];
};

export type DecisionView = {
	key: string;
	text: string;
	time: string;
};

export type AliasView = {
	key: string;
	integration: string;
	name: string;
	/** When Rezible last recorded the alias; undefined when nothing was recorded. */
	lastRecordedAt?: string;
	/** Set when the alias joined the entity through a confirmed match. */
	mergedNote?: string;
};

export type ProposalValueView = {
	key: string;
	value: string;
	/** The entity's display name, when it differs from the value. */
	displayName?: string;
	aliases: AliasView[];
	/** No entity holds the value any more. */
	unheld: boolean;
};

export type EvidenceView = {
	integration: string;
	name: string;
	resourceRef: string;
	assertion: string;
	recorded: string;
};

export type RationalePart = {
	key: string;
	text: string;
	/** Rezible writes values in backticks; they are shown as code. */
	code: boolean;
};

export type ProposalView = {
	id: string;
	/** "checkout and checkout-api". */
	label: string;
	status: ProposalStatusView;
	values: ProposalValueView[];
	/** Set when both values already belong to one entity, whose aliases are shown once. */
	sharedEntity?: { kind: string; aliases: AliasView[] };
	rationale: RationalePart[];
	origin: string;
	evidence: EvidenceView;
	decisions: DecisionView[];
	created: string;
};

export type ImpliedProposalView = {
	key: string;
	values: string;
	/** Who rejected it and when, for a rejected proposal. */
	rejection?: string;
};

export type ConfirmQuestion = {
	title: string;
	consequence: string;
};

export type EntityRowView = {
	id: string;
	category: string;
	kind: string;
	displayName: string;
	values: string[];
	aliases: AliasView[];
	/** A pending proposal naming the entity. */
	possibleMatchProposalId?: string;
};

/** The label and the decisions any member can make for a proposal in its current status. */
export function proposalStatusView(status: KnowledgeProposal["attributes"]["status"]): ProposalStatusView {
	if (status === "pending") {
		return { label: "Proposed match", tone: "pending", actions: ["confirm", "reject"] };
	}
	if (status === "rejected") {
		return { label: "Rejected", tone: "rejected", actions: ["confirm"] };
	}
	return { label: "Confirmed", tone: "confirmed", actions: [] };
}

export function originLabel(origin: KnowledgeProposal["attributes"]["origin"]): string {
	if (origin === "identity_conflict") {
		return "A source names it differently";
	}
	return "Similar names";
}

export function decisionViews(decisions: KnowledgeProposalDecision[]): DecisionView[] {
	return decisions.map((decision, index) => {
		let text: string;
		if (decision.status === "rejected") {
			text = `Rejected by ${decision.user.name}`;
		} else if (decision.impliedByProposalId) {
			text = `Confirmed by ${decision.user.name} with another match`;
		} else {
			text = `Confirmed by ${decision.user.name}`;
		}
		return { key: `${index}:${decision.createdAt}`, text, time: formatTime(decision.createdAt) };
	});
}

export function aliasViews(aliases: KnowledgeGraphEntityAlias[]): AliasView[] {
	return aliases.map((alias) => {
		const view: AliasView = {
			key: alias.id,
			integration:
				alias.integrationDisplayName || alias.provider || alias.attributes.resourceRef.provider,
			name: alias.name || alias.attributes.resourceRef.resourceRef,
			lastRecordedAt: alias.lastRecordedAt || undefined,
		};

		const merge = alias.mergedByProposal;
		if (merge) {
			const confirmer = merge.confirmedBy?.name ?? "someone";
			view.mergedNote = `Joined through a match confirmed by ${confirmer} on ${formatTime(merge.confirmedAt)}`;
		}
		return view;
	});
}

export function proposalValueViews(values: KnowledgeProposalValue[]): ProposalValueView[] {
	return values.map((value) => {
		const entity = value.entity;
		if (!entity) {
			return { key: value.value, value: value.value, aliases: [], unheld: true };
		}

		const view: ProposalValueView = {
			key: value.value,
			value: value.value,
			aliases: aliasViews(entity.aliases),
			unheld: false,
		};
		if (entity.displayName && entity.displayName !== value.value) {
			view.displayName = entity.displayName;
		}
		return view;
	});
}

export function evidenceView(evidence: KnowledgeProposalEvidence): EvidenceView {
	return {
		integration: evidence.integrationDisplayName || evidence.provider,
		name: evidence.displayName || evidence.resourceRef,
		resourceRef: evidence.resourceRef,
		assertion: evidence.assertion.replaceAll("_", " "),
		recorded: formatTime(evidence.effectiveAt),
	};
}

export function rationaleParts(rationale: string): RationalePart[] {
	return rationale
		.split("`")
		.map((text, index) => ({ key: `${index}`, text, code: index % 2 === 1 }))
		.filter((part) => part.text !== "");
}

function sharedEntity(proposal: KnowledgeProposal): ProposalView["sharedEntity"] {
	const [first, second] = proposal.attributes.values.map((value) => value.entity);
	if (!first || !second || first.id !== second.id) {
		return undefined;
	}
	return { kind: proposal.attributes.kind, aliases: aliasViews(first.aliases) };
}

export function proposalView(proposal: KnowledgeProposal): ProposalView {
	const attributes = proposal.attributes;
	return {
		id: proposal.id,
		label: attributes.values.map((value) => value.value).join(" and "),
		status: proposalStatusView(attributes.status),
		values: proposalValueViews(attributes.values),
		sharedEntity: sharedEntity(proposal),
		rationale: rationaleParts(attributes.rationale),
		origin: originLabel(attributes.origin),
		evidence: evidenceView(attributes.evidence),
		decisions: decisionViews(attributes.decisions),
		created: formatTime(attributes.createdAt),
	};
}

/** What confirming asks before it merges: the two values, as one entity of the proposal's kind. */
export function confirmQuestion(proposal: KnowledgeProposal): ConfirmQuestion {
	const [first, second] = proposal.attributes.values.map((value) => value.value);
	return {
		title: `Treat ${first} and ${second} as one ${proposal.attributes.kind}?`,
		consequence: "Rezible will merge them. This can't be undone.",
	};
}

export function impliedProposalViews(implies: KnowledgeProposalImplication[]): ImpliedProposalView[] {
	return implies.map((implied) => {
		const view: ImpliedProposalView = {
			key: implied.id,
			values: implied.values.join(" and "),
		};
		if (implied.status === "rejected") {
			const rejecter = implied.rejectedBy?.name ?? "someone";
			view.rejection = `rejected by ${rejecter} on ${formatTime(implied.rejectedAt)}`;
		}
		return view;
	});
}

export type MergeImpactView = {
	/** Which entity survives and which becomes a redirect to it. */
	survivor: string;
	/** The records that move to the survivor, counted; empty when none do. */
	moves: string[];
	/**
	 * The health profiles the merged entity loses where the survivor already has one; undefined when none do.
	 * They are retired, never combined with the survivor's configuration.
	 */
	retiredHealthProfiles?: string;
};

function counted(count: number, singular: string, plural: string): string | undefined {
	if (count === 0) {
		return undefined;
	}
	if (count === 1) {
		return `1 ${singular}`;
	}
	return `${count} ${plural}`;
}

/** What confirming a proposal's merge changes, as the confirmation dialog lists it. */
export function mergeImpactView(impact: KnowledgeProposalMergeImpact): MergeImpactView {
	const moves = [
		counted(impact.learningSubjects, "learning about it", "learnings about it"),
		counted(impact.changeInvolvements, "change link", "change links"),
	].filter((move): move is string => move !== undefined);

	return {
		survivor: `${impact.mergedName} becomes part of ${impact.survivorName}.`,
		moves,
		retiredHealthProfiles: retiredHealthProfilesView(impact),
	};
}

function retiredHealthProfilesView(impact: KnowledgeProposalMergeImpact): string | undefined {
	const retired = counted(impact.retiredHealthProfiles, "health profile", "health profiles");
	if (retired === undefined) {
		return undefined;
	}
	const verb = impact.retiredHealthProfiles === 1 ? "is" : "are";
	return `${impact.survivorName} keeps its health configuration; ${retired} of ${impact.mergedName} ${verb} retired, not combined.`;
}

/** The proposal naming each entity, by entity ID, from a list of pending proposals; the last listed wins. */
export function possibleMatchesByEntity(proposals: KnowledgeProposal[]): Map<string, string> {
	const matches = new Map<string, string>();
	for (const proposal of proposals) {
		for (const value of proposal.attributes.values) {
			const entityId = value.entity?.id;
			if (entityId) {
				matches.set(entityId, proposal.id);
			}
		}
	}
	return matches;
}

export function entityRowView(
	entity: KnowledgeGraphEntity,
	possibleMatches: Map<string, string>
): EntityRowView {
	const attributes = entity.attributes;
	const values = attributes.linkingAttributes.map((linkingAttribute) => linkingAttribute.value);
	let displayName = attributes.displayName;
	if (!displayName) {
		displayName = values[0] ?? "Unnamed";
	}
	return {
		id: entity.id,
		category: attributes.category,
		kind: entityKindLabel(attributes.kind),
		displayName,
		values,
		aliases: aliasViews(attributes.aliases),
		possibleMatchProposalId: possibleMatches.get(entity.id),
	};
}
