import { createQuery } from "@tanstack/svelte-query";

import { getAlertServiceMatchesOptions } from "$lib/api";

import { serviceMatchesView } from "./alertmanagerServiceMatches";

// Reads which of an installation's alerts in the last 24 hours named a service.
export class AlertmanagerServiceMatchesController {
	query;

	view = $derived.by(() => {
		const data = this.query.data;
		if (!data) {
			return undefined;
		}
		return serviceMatchesView(data.data);
	});

	// createQuery reads its options at once, so the query is created from the argument, not a field the
	// constructor has yet to assign.
	constructor(installationId: () => string) {
		this.query = createQuery(() => getAlertServiceMatchesOptions({ path: { id: installationId() } }));
	}
}
