import { getEventOptions } from "$lib/api";
import { createQuery } from "@tanstack/svelte-query";
import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";
import { Context, type Getter } from "runed";
import type { StatusPresentation } from "$components/common/status-badge/status";
import { eventAttributeEntries, eventRowPresentation } from "$features/events/lib/presentation";

const failedStatus: StatusPresentation = {
	label: "Failed",
	tone: "danger",
	icon: RiErrorWarningLine,
	description: "Work on the event failed and will not be retried.",
};

export class EventViewController {
	// Queries read their options while the class initialises, before the constructor assigns the getter.
	private idFn = $state.raw<Getter<string>>(() => "");
	eventId = $derived.by(() => this.idFn());

	constructor(idFn: Getter<string>) {
		this.idFn = idFn;
	}

	eventQuery = createQuery(() =>
		getEventOptions({ path: { id: this.eventId }, query: { withProjection: true } })
	);
	event = $derived(this.eventQuery.data?.data);
	attributes = $derived(this.event?.attributes);
	presentation = $derived(this.event ? eventRowPresentation(this.event) : undefined);
	eventTitle = $derived(this.presentation?.title ?? "");
	status = $derived(this.attributes?.failure ? failedStatus : undefined);
	recordedAttributes = $derived(this.event ? eventAttributeEntries(this.event) : []);
	projection = $derived(this.attributes?.projection?.attributes);
}

const ctx = new Context<EventViewController>("EventViewController");
export const initEventViewController = (idFn: Getter<string>) => ctx.set(new EventViewController(idFn));
export const useEventViewController = () => ctx.get();
