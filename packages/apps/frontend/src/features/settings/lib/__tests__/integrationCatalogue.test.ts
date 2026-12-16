import { describe, expect, test } from "bun:test";

import type { InstallableIntegration, IntegrationInstallation } from "$lib/api";
import { formatShortDateTime } from "$lib/time";

import {
	capabilityPills,
	connectionStatus,
	lastDataLabel,
	type CatalogueProviderInput,
} from "../integrationCatalogue";

const definition = (name: string, displayName: string, capabilities: string[]): InstallableIntegration => ({
	name,
	displayName,
	description: "",
	provider: "test",
	oauthInstall: false,
	capabilities,
	links: [],
	receivesEvents: false,
});

const installation = (name: string, displayName: string, capabilities: string[] = []) =>
	({
		id: `${name}-${displayName}`,
		attributes: {
			name,
			displayName,
			provider: "test",
			providerInstallationRef: displayName,
			capabilities,
			userSettings: {},
		},
	}) as IntegrationInstallation;

const slack = (installations: IntegrationInstallation[]): CatalogueProviderInput => ({
	displayName: "Slack",
	connectionNoun: "workspaces",
	installable: [definition("slack_agent", "Slack Agent", ["chat_context"])],
	installations,
});

describe("connectionStatus", () => {
	test("says not connected without connections", () => {
		expect(connectionStatus(slack([]))).toBe("Not connected");
	});

	test("hides connection names that repeat the app name", () => {
		const grafana: CatalogueProviderInput = {
			displayName: "Grafana",
			connectionNoun: "installations",
			installable: [definition("grafana", "Grafana", ["logs"])],
			installations: [installation("grafana", "Grafana")],
		};

		expect(connectionStatus(grafana)).toBe("Connected");
	});

	test("names one workspace and lists its apps", () => {
		const status = connectionStatus(
			slack([installation("slack_agent", "Acme"), installation("slack_incidents", "Acme")])
		);

		expect(status).toBe("Acme · Agent, Incidents");
	});

	test("counts several connections", () => {
		const status = connectionStatus(
			slack([installation("slack_agent", "Acme"), installation("slack_agent", "Globex")])
		);

		expect(status).toBe("2 workspaces");
	});
});

describe("capabilityPills", () => {
	test("labels user-facing capabilities once and leaves out internal ones", () => {
		const github: CatalogueProviderInput = {
			displayName: "GitHub",
			connectionNoun: "accounts",
			installable: [definition("github", "Github", ["event_sync", "code_changes", "repositories"])],
			installations: [installation("github", "acme", ["event_sync", "code_changes", "repositories"])],
		};

		expect(capabilityPills(github)).toEqual(["Code changes", "Repositories"]);
	});
});

describe("lastDataLabel", () => {
	const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
	const active = (lastEventReceivedAt: string | null, lastSyncedAt: string | null) =>
		({
			...installation("github", "Acme"),
			attributes: { ...installation("github", "Acme").attributes, lastEventReceivedAt, lastSyncedAt },
		}) as IntegrationInstallation;
	const github = (
		installations: IntegrationInstallation[],
		receivesEvents = true
	): CatalogueProviderInput => ({
		displayName: "GitHub",
		connectionNoun: "accounts",
		installable: [{ ...definition("github", "GitHub", []), receivesEvents }],
		installations,
	});

	test("shows the more recent of the last event and the last sync", () => {
		const fiveMinutesAgo = minutesAgo(5);
		const thirtyMinutesAgo = minutesAgo(30);
		expect(lastDataLabel(github([active(fiveMinutesAgo, thirtyMinutesAgo)]))).toBe(
			`Last data ${formatShortDateTime(fiveMinutesAgo)}`
		);
		expect(lastDataLabel(github([active(minutesAgo(90), thirtyMinutesAgo)]))).toBe(
			`Synced ${formatShortDateTime(thirtyMinutesAgo)}`
		);
	});

	test("says no data has arrived for an installation that sends events", () => {
		expect(lastDataLabel(github([active(null, null)]))).toBe("No data yet");
	});

	test("says nothing for an installation that sends no events", () => {
		expect(lastDataLabel(github([active(null, null)], false))).toBeUndefined();
	});

	test("only checks installed apps on a multi-app provider", () => {
		const slackProvider: CatalogueProviderInput = {
			displayName: "Slack",
			connectionNoun: "workspaces",
			installable: [
				{ ...definition("slack_agent", "Slack Agent", []), receivesEvents: true },
				{ ...definition("slack_incidents", "Slack Incidents", []), receivesEvents: false },
			],
			installations: [
				{
					...installation("slack_incidents", "Acme"),
					attributes: {
						...installation("slack_incidents", "Acme").attributes,
						lastEventReceivedAt: null,
						lastSyncedAt: null,
					},
				} as IntegrationInstallation,
			],
		};

		expect(lastDataLabel(slackProvider)).toBeUndefined();
	});
});
