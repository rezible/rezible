import { z } from "zod";

import type {
	IntegrationSettingsDefinition,
	IntegrationUserSettings,
} from "$features/settings/lib/integrationSettingsForms.svelte";

// The backend's labels when an installation has no service_labels setting.
export const defaultServiceLabels = ["service", "service_name", "app", "app_kubernetes_io_name"];

// The backend's labels when an installation has no environment_labels setting.
export const defaultEnvironmentLabels = ["environment", "env"];

// The backend reads no segment label when an installation has no segment_labels setting.
const defaultSegmentLabels: string[] = [];

const labelNamePattern = /^[a-zA-Z_][a-zA-Z0-9_]*$/;

// Labels are edited as text: names separated by commas, spaces or new lines.
export const parseLabelNames = (text: string): string[] => {
	return text.split(/[\s,]+/).filter((label) => label !== "");
};

const labelNamesText = z.string().superRefine((text, ctx) => {
	const seen = new Set<string>();
	for (const label of parseLabelNames(text)) {
		if (!labelNamePattern.test(label)) {
			ctx.addIssue({ code: "custom", message: `"${label}" is not a valid label name.` });
			return;
		}
		if (seen.has(label)) {
			ctx.addIssue({ code: "custom", message: `"${label}" is listed more than once.` });
			return;
		}
		seen.add(label);
	}
});

const alertmanagerSettingsSchema = z.object({
	serviceLabels: labelNamesText,
	environmentLabels: labelNamesText,
	segmentLabels: labelNamesText,
});

export type AlertmanagerSettings = z.infer<typeof alertmanagerSettingsSchema>;

const readLabelNames = (value: unknown, defaults: string[]): string[] => {
	if (!Array.isArray(value)) {
		return defaults;
	}
	return value.filter((label): label is string => typeof label === "string");
};

export const alertmanagerSettings: IntegrationSettingsDefinition<AlertmanagerSettings> = {
	schema: alertmanagerSettingsSchema,

	read: (userSettings) => ({
		serviceLabels: readLabelNames(userSettings.service_labels, defaultServiceLabels).join(", "),
		environmentLabels: readLabelNames(userSettings.environment_labels, defaultEnvironmentLabels).join(
			", "
		),
		segmentLabels: readLabelNames(userSettings.segment_labels, defaultSegmentLabels).join(", "),
	}),

	// An empty list is saved explicitly: it turns the lookup off rather than restoring the defaults.
	write: (values, userSettings) => ({
		...userSettings,
		service_labels: parseLabelNames(values.serviceLabels),
		environment_labels: parseLabelNames(values.environmentLabels),
		segment_labels: parseLabelNames(values.segmentLabels),
	}),
};

const webhookUrlPlaceholder = "<webhook url>";

// The routing example wraps the existing routing tree so existing notifications keep their receivers, and sends
// Rezible only production alerts.
export const routingExample = (webhookUrl?: string): string => {
	const url = webhookUrl ?? webhookUrlPlaceholder;
	return `receivers:
  - name: rezible
    webhook_configs:
      - url: ${url}
        send_resolved: true
        max_alerts: 0
route:
  receiver: existing-default
  # Copy the old root's group_by, group_wait, group_interval and repeat_interval
  # here, preserving any explicit values. Omitted values keep their defaults.
  routes:
    # Only production alerts go to Rezible: staging alerts often share names with
    # production ones, and each alert Rezible receives can raise a situation and a
    # notice. Use the label and value your alerts carry for their environment.
    - receiver: rezible
      matchers:
        - environment="production"
      continue: true
      repeat_interval: 4h
    # Move the ENTIRE previous root route here, including its receiver,
    # settings and child routes. This example shows a root with no children.
    - receiver: existing-default
`;
};
