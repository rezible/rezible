import { reviewPanelModel } from "$features/incidents/lib/review";
import { Context } from "runed";
import { resolve } from "$app/paths";
import type { IncidentAttributes } from "$lib/api";
import type { StatusPresentation } from "$components/common/status-badge/status";
import { formatDuration, isValidTime } from "$lib/time";
import { safeExternalUrl } from "$lib/utils";
import { situationStageStatus } from "$features/situations/lib/status";
import { investigationHref, situationHref } from "$features/situations/lib/routes";
import { incidentServiceImpacts } from "$features/incidents/lib/impacts";
import { isExternalResource } from "$features/incidents/lib/response";
import { incidentSeverityStatus } from "$features/incidents/lib/status";
import { useIncidentView } from "../controller.svelte";

export type IncidentFact =
	| { key: string; label: string; kind: "status"; status: StatusPresentation }
	| { key: string; label: string; kind: "text"; text: string };

export type IncidentReviewState =
	| { kind: "pending" }
	| {
			kind: "attached";
			status: StatusPresentation;
			explanation: string;
			ownerName: string | undefined;
			reportHref: string;
			primaryAction: boolean;
	  };

export type LinkedSituationView = {
	id: string;
	title: string;
	reference: string;
	href: string;
	/** Set once the situation's investigation has started. */
	investigationHref: string | undefined;
	status: StatusPresentation;
	/** Set on the situation reported when the incident was declared without one. */
	createdForIncident: boolean;
};

export type IncidentExternalLink = { key: string; label: string; url: string };

class IncidentOverviewController {
	view = useIncidentView();
	attributes = $derived(this.view.incident?.attributes);

	title = $derived(this.attributes?.title ?? "Incident");
	summary = $derived(this.attributes?.summary.trim() ?? "");
	provider = $derived(this.attributes?.ref?.provider);
	updatedAt = $derived(this.validTime(this.attributes?.updatedAt));
	openedAt = $derived(this.validTime(this.attributes?.openedAt));
	resolvedAt = $derived(this.validTime(this.attributes?.resolvedAt));
	declaredBy = $derived(this.attributes?.declaredBy?.attributes?.name);

	facts = $derived(this.attributes ? this.buildFacts(this.attributes) : []);
	services = $derived(this.attributes ? incidentServiceImpacts(this.attributes) : []);
	situations = $derived(this.buildSituations());
	teams = $derived(
		(this.attributes?.teams ?? []).map((link) => ({ id: link.team.id, name: link.team.attributes.name }))
	);
	tags = $derived(
		(this.attributes?.tags ?? []).map((tag) => ({
			id: tag.id,
			label: `${tag.attributes.key}: ${tag.attributes.value}`,
		}))
	);
	links = $derived(this.buildLinks());

	retrospectiveQuery = $derived(this.view.retrospectiveQuery);
	/** The review's state, or undefined when the incident has no retrospective and will not start one. */
	review = $derived(this.buildReview());

	private buildFacts(attributes: IncidentAttributes): IncidentFact[] {
		let duration = formatDuration(attributes.openedAt, attributes.resolvedAt);
		if (duration && !attributes.resolvedAt) {
			duration = `${duration} so far`;
		}

		const facts: IncidentFact[] = [
			{
				key: "severity",
				label: "Severity",
				kind: "status",
				status: incidentSeverityStatus(attributes.severity),
			},
			{
				key: "type",
				label: "Type",
				kind: "text",
				text: attributes.type?.attributes?.name ?? "Unspecified",
			},
			{ key: "duration", label: "Duration", kind: "text", text: duration ?? "Unknown" },
		];

		for (const field of attributes.fieldSelections) {
			facts.push({
				key: `field:${field.fieldId}`,
				label: field.fieldName,
				kind: "text",
				text: field.option.attributes.value,
			});
		}
		return facts;
	}

	private validTime(value: string | null | undefined) {
		if (isValidTime(value)) {
			return value;
		}
		return undefined;
	}

	private buildSituations(): LinkedSituationView[] {
		return (this.attributes?.situations ?? []).map((situation) => {
			let investigation: string | undefined;
			if (situation.investigationId) {
				investigation = investigationHref(situation.reference);
			}
			return {
				id: situation.id,
				title: situation.title,
				reference: situation.reference,
				href: situationHref(situation.reference),
				investigationHref: investigation,
				status: situationStageStatus(situation.stage),
				createdForIncident: situation.createdForIncident,
			};
		});
	}

	private buildReview(): IncidentReviewState | undefined {
		const attributes = this.attributes;
		if (!attributes) {
			return undefined;
		}

		if (!this.view.hasRetrospective) {
			// Resolving a managed incident starts its retrospective.
			if (attributes.responseState !== "resolved" && !isExternalResource(attributes)) {
				return { kind: "pending" };
			}
			return undefined;
		}

		const retrospective = this.view.retrospective;
		if (!retrospective) {
			return undefined;
		}

		const reviewModel = reviewPanelModel(retrospective.attributes);
		return {
			kind: "attached",
			status: reviewModel.status,
			explanation: reviewModel.explanation,
			ownerName: retrospective.attributes.owner?.attributes?.name,
			reportHref: resolve("/incidents/[ref]/[[view=incidentView]]", {
				ref: attributes.reference,
				view: "report",
			}),
			primaryAction: retrospective.attributes.state !== "closed",
		};
	}

	private buildLinks(): IncidentExternalLink[] {
		const links: IncidentExternalLink[] = [];
		const ticket = this.attributes?.externalTicket;
		const ticketUrl = safeExternalUrl(ticket?.url);
		if (ticketUrl) {
			links.push({ key: "ticket", label: ticket?.title || "External ticket", url: ticketUrl });
		}
		const chatUrl = safeExternalUrl(this.attributes?.chatChannel?.url);
		if (chatUrl) {
			links.push({ key: "chat", label: "Chat channel", url: chatUrl });
		}
		const callUrl = safeExternalUrl(this.attributes?.primaryVideoConference?.attributes.joinUrl);
		if (callUrl) {
			links.push({ key: "call", label: "Video call", url: callUrl });
		}
		return links;
	}
}

const context = new Context<IncidentOverviewController>("IncidentOverviewController");
export const initIncidentOverviewController = () => context.set(new IncidentOverviewController());
export const useIncidentOverviewController = () => context.get();
