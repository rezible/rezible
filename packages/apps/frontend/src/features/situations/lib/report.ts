import type { Environment } from "$lib/api";

/** The environment a report is in unless the reporter picks another: the only production one, when there is exactly one. */
export function defaultReportEnvironmentId(environments: Environment[]): string {
	const production = environments.filter((environment) => environment.attributes.isProduction);
	if (production.length === 1) {
		return production[0].id;
	}
	return "";
}
