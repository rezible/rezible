import { Context } from "runed";
import { resolve } from "$app/paths";
import { createQuery, queryOptions } from "@tanstack/svelte-query";
import { getAlertMetrics, type ApiError, type GetAlertMetricsResponse } from "$lib/api";
import { attentionStatus } from "$features/signals/lib/attention";
import { signalActivitySummary } from "$features/signals/lib/metrics";
import { useAlertViewController } from "../controller.svelte";

const METRICS_PERIOD_HOURS = 168;

// The query key holds the period, not its bounds, so each fetch, including a refetch, computes them afresh.
const alertMetricsOptions = (alertId: string) =>
	queryOptions<GetAlertMetricsResponse, ApiError>({
		queryKey: [{ _id: "getAlertMetrics", path: { id: alertId } }, { periodHours: METRICS_PERIOD_HOURS }],
		queryFn: async ({ signal }: { signal: AbortSignal }) => {
			const now = Date.now();
			const from = new Date(now - METRICS_PERIOD_HOURS * 3_600_000).toISOString();
			const to = new Date(now).toISOString();
			const { data } = await getAlertMetrics({
				path: { id: alertId },
				query: { from, to },
				signal,
				throwOnError: true,
			});
			return data;
		},
	});

export class AlertOverviewController {
	private view = useAlertViewController();

	definition = $derived(this.view.alert?.attributes);
	title = $derived(this.definition?.title ?? "");
	description = $derived(this.definition?.description ?? "");
	definitionText = $derived(this.definition?.definition ?? "");
	expression = $derived(this.definition?.expression ?? "");
	rosterName = $derived(this.definition?.roster?.attributes?.name);
	rosterId = $derived(this.definition?.roster?.id);
	status = $derived(attentionStatus(this.definition?.attention));
	groupLabels = $derived(this.definition?.identityGroupLabels.join(", ") ?? "");
	expressionOrigin = $derived(this.definition?.expressionOrigin ?? "");
	activityHref = $derived(
		resolve("/signals/[id]/[[view=signalView]]", { id: this.view.alertId, view: "events" })
	);

	metricsQuery = createQuery(() => alertMetricsOptions(this.view.alertId));

	activity = $derived.by(() => {
		const metrics = this.metricsQuery.data?.data;
		if (!metrics) {
			return undefined;
		}
		return signalActivitySummary(metrics);
	});
}

const ctx = new Context<AlertOverviewController>("AlertOverviewController");
export const initAlertOverviewController = () => ctx.set(new AlertOverviewController());
