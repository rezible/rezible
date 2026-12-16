import type { InstallableIntegration, IntegrationInstallation } from "$lib/api";
import { formatShortDateTime } from "$lib/time";

const capabilityLabels: Record<string, string> = {
	alerts: "Alerts",
	deployments: "Deployments",
	chat_context: "Chat",
	incident_management: "Incident channels",
	video_conferencing: "Video calls",
	code_changes: "Code changes",
	repositories: "Repositories",
	logs: "Logs",
	metrics: "Metrics",
};

const maxCapabilityPills = 3;

// Short names for providers that offer several apps, such as Slack.
const appLabels: Record<string, string> = {
	slack_agent: "Agent",
	slack_incidents: "Incidents",
};

export type CatalogueProviderInput = {
	displayName: string;
	// Plural noun for this provider's connections, such as "workspaces".
	connectionNoun: string;
	installable: InstallableIntegration[];
	installations: IntegrationInstallation[];
};

// User-facing capability labels. Internal capabilities, such as event_sync, have no label and are left out.
export const capabilityPills = (provider: CatalogueProviderInput): string[] => {
	const capabilities = [
		...provider.installable.flatMap((intg) => intg.capabilities),
		...provider.installations.flatMap((installation) => installation.attributes.capabilities),
	];

	const labels = new Set<string>();
	for (const capability of capabilities) {
		const label = capabilityLabels[capability];
		if (label) {
			labels.add(label);
		}
	}
	return Array.from(labels).slice(0, maxCapabilityPills);
};

// Describes what is connected, or "Not connected" when nothing is.
// Connections named after the app itself (such as "Grafana") say nothing new, so only
// names that identify an account or workspace are shown, with "Connected" when none does.
export const connectionStatus = (provider: CatalogueProviderInput): string => {
	if (provider.installations.length === 0) {
		return "Not connected";
	}

	const appNames = new Set([provider.displayName, ...provider.installable.map((intg) => intg.displayName)]);
	// Several apps can connect the same workspace, so names are counted once.
	const connectionNames = new Set<string>();
	for (const installation of provider.installations) {
		const name = installation.attributes.displayName;
		if (!appNames.has(name)) {
			connectionNames.add(name);
		}
	}

	if (connectionNames.size > 1) {
		return `${connectionNames.size} ${provider.connectionNoun}`;
	}

	const [connectionName] = connectionNames;
	const label = connectionName ?? "Connected";

	const definitionNames = new Set([
		...provider.installable.map((intg) => intg.name),
		...provider.installations.map((installation) => installation.attributes.name),
	]);
	if (definitionNames.size < 2) {
		return label;
	}

	const installedApps = new Set(provider.installations.map((installation) => installation.attributes.name));
	const appList = Array.from(installedApps, (name) => appLabels[name] ?? name).toSorted();
	return `${label} · ${appList.join(", ")}`;
};

// The latest of a time across the provider's installations, or undefined when none has it.
const latestTime = (times: (string | null)[]): string | undefined => {
	let latest: string | undefined;
	for (const time of times) {
		if (!time) {
			continue;
		}
		if (!latest || Date.parse(time) > Date.parse(latest)) {
			latest = time;
		}
	}
	return latest;
};

// When the provider's installations last sent data, by delivery or by sync, or undefined when nothing is
// connected or the provider sends none.
export const lastDataLabel = (provider: CatalogueProviderInput): string | undefined => {
	if (provider.installations.length === 0) {
		return undefined;
	}
	const lastEvent = latestTime(provider.installations.map((intg) => intg.attributes.lastEventReceivedAt));
	const lastSync = latestTime(provider.installations.map((intg) => intg.attributes.lastSyncedAt));

	if (lastEvent && (!lastSync || Date.parse(lastEvent) >= Date.parse(lastSync))) {
		return `Last data ${formatShortDateTime(lastEvent)}`;
	}
	if (lastSync) {
		return `Synced ${formatShortDateTime(lastSync)}`;
	}
	const installedNames = new Set(provider.installations.map((intg) => intg.attributes.name));
	if (provider.installable.some((intg) => installedNames.has(intg.name) && intg.receivesEvents)) {
		return "No data yet";
	}
	return undefined;
};
