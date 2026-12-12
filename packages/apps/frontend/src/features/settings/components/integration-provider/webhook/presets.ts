import type { IntegrationInstallation } from "$lib/api";

export const webhookIntegrationName = "webhook";

export type WebhookPreset = {
	value: string;
	label: string;
	// Who posts to an installation's URL, as the start of a sentence.
	sender: string;
};

// Payload formats Rezible defines. An installation's preset is chosen when it is installed and never changes.
export const webhookPresets: WebhookPreset[] = [
	{ value: "deployment", label: "Deployments", sender: "Your pipelines report deployments" },
];

export const defaultWebhookPreset = "deployment";

const installedPreset = (metadata: Record<string, string> | undefined) => {
	const preset = metadata?.preset ?? "";
	return { preset, known: webhookPresets.find((candidate) => candidate.value === preset) };
};

// An installed webhook's preset comes from its metadata. An unknown preset is shown as sent.
export const installedPresetLabel = (metadata: Record<string, string> | undefined) => {
	const { preset, known } = installedPreset(metadata);
	return known?.label ?? preset;
};

export const installedPresetSender = (metadata: Record<string, string> | undefined) =>
	installedPreset(metadata).known?.sender ?? "Your systems post events";

export const hasPresetInstalled = (installations: IntegrationInstallation[], preset: string) =>
	installations.some((installation) => installedPreset(installation.attributes.metadata).preset === preset);
