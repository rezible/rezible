import { getEventOptions } from "$lib/api";
import { createQuery } from "@tanstack/svelte-query";
import RiErrorWarningLine from "remixicon-svelte/icons/error-warning-line";
import { Context, watch, type Getter } from "runed";
import type { StatusPresentation } from "$components/common/status-badge/status";
import { eventAttributeEntries, eventRowPresentation } from "$features/events/lib/presentation";

const failedStatus: StatusPresentation = {
	label: "Failed",
	tone: "danger",
	icon: RiErrorWarningLine,
	description: "Work on the event failed and will not be retried.",
};

export class EventViewController {
	eventId = $state<string>(null!);

	constructor(idFn: Getter<string>) {
		this.eventId = idFn();
		watch(idFn, (id) => {
			this.eventId = id;
		});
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
