import type { Component } from "svelte";

import type { InstallableIntegration } from "$lib/api";

import RiAlarmWarningLine from "remixicon-svelte/icons/alarm-warning-line";
import RiFlaskLine from "remixicon-svelte/icons/flask-line";
import RiGithubFill from "remixicon-svelte/icons/github-fill";
import RiLineChartLine from "remixicon-svelte/icons/line-chart-line";
import RiPlugLine from "remixicon-svelte/icons/plug-line";
import RiSlackFill from "remixicon-svelte/icons/slack-fill";
import RiWebhookLine from "remixicon-svelte/icons/webhook-line";

export type IntegrationProviderInfo = {
	name: string;
	displayName: string;
	description: string;
	icon: Component;
	// Plural noun for this provider's connections, such as "workspaces".
	connectionNoun: string;
};

// The order to connect providers in. Providers not listed come after these, and Demo comes last.
const connectOrder = ["alertmanager", "grafana", "webhook", "github", "slack"];

const connectRank = (name: string) => {
	if (name === "demo") {
		return connectOrder.length + 1;
	}
	const position = connectOrder.indexOf(name);
	if (position === -1) {
		return connectOrder.length;
	}
	return position;
};

export const compareProviderOrder = (a: IntegrationProviderInfo, b: IntegrationProviderInfo) => {
	return connectRank(a.name) - connectRank(b.name) || a.displayName.localeCompare(b.displayName);
};

const knownProviders: Record<string, Omit<IntegrationProviderInfo, "name">> = {
	alertmanager: {
		displayName: "Alertmanager",
		description: "Alerts become situations that Rezible investigates.",
		icon: RiAlarmWarningLine,
		connectionNoun: "installations",
	},
	github: {
		displayName: "GitHub",
		description: "Shows which pull requests shipped before an alert.",
		icon: RiGithubFill,
		connectionNoun: "accounts",
	},
	slack: {
		displayName: "Slack",
		description: "Posts situation notices and runs incidents in Slack channels.",
		icon: RiSlackFill,
		connectionNoun: "workspaces",
	},
	grafana: {
		displayName: "Grafana",
		description: "Logs and metrics that a situation's brief can cite.",
		icon: RiLineChartLine,
		connectionNoun: "installations",
	},
	webhook: {
		displayName: "Webhook",
		description:
			"Events your systems post in a format Rezible defines, such as deployments from your pipelines.",
		icon: RiWebhookLine,
		connectionNoun: "webhooks",
	},
	demo: {
		displayName: "Demo",
		description: "Sample data to explore Rezible without connecting anything.",
		icon: RiFlaskLine,
		connectionNoun: "connections",
	},
};

export const getIntegrationProviderInfo = (
	name: string,
	installable: InstallableIntegration[] = []
): IntegrationProviderInfo => {
	const known = knownProviders[name];
	if (known) {
		return { name, ...known };
	}

	const firstIntegration = installable.at(0);
	return {
		name,
		displayName: firstIntegration?.displayName ?? name,
		description: firstIntegration?.description ?? "",
		icon: RiPlugLine,
		connectionNoun: "connections",
	};
};
