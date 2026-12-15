import { listEventsOptions } from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { eventRowPresentation } from "$features/events/lib/presentation";
import { useAlertViewController } from "../controller.svelte";

export class AlertEventsViewController {
	private alertView = useAlertViewController();

	// Another signal's events never show while this one's load.
	paginatedEventsQuery = createPaginatedQuery({
		queryOptions: (pagination) =>
			listEventsOptions({ query: { ...pagination, alertId: this.alertView.alertId } }),
		resetWhen: () => this.alertView.alertId,
		keepPreviousQueryData: false,
	});

	query = $derived(this.paginatedEventsQuery.query);

	rows = $derived.by(() => {
		const events = this.query.data?.data;
		if (!events) {
			return undefined;
		}
		return events.map(eventRowPresentation);
	});
}
