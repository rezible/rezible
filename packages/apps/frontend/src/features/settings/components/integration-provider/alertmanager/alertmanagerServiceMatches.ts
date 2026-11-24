import type { AlertServiceMatches } from "$lib/api";

export type ServiceMatchesView =
	| { kind: "none"; message: string }
	| {
			kind: "alerts";
			/** "3 of 5 alerts in the last 24 hours named a service." */
			message: string;
			/** Label names on the alerts that named no service, most common first. */
			unmatchedLabels: { name: string; alerts: number }[];
	  };

const alertsWord = (count: number) => {
	if (count === 1) {
		return "alert";
	}
	return "alerts";
};

// States what the installation's recent alerts named, without implying that unmatched ones are wrong.
export const serviceMatchesView = (matches: AlertServiceMatches): ServiceMatchesView => {
	if (matches.alerts === 0) {
		return { kind: "none", message: "No alerts in the last 24 hours." };
	}

	const message = `${matches.withService} of ${matches.alerts} ${alertsWord(matches.alerts)} in the last 24 hours named a service.`;
	return { kind: "alerts", message, unmatchedLabels: matches.unmatchedLabels };
};
