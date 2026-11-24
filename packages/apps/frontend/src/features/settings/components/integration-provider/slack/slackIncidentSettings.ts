import { z } from "zod";

import {
	type IntegrationSettingsDefinition,
	readSettingsObject,
	readString,
} from "$features/settings/lib/integrationSettingsForms.svelte";

const slackIncidentSettingsSchema = z.object({
	AnnouncementChannelID: z.string().trim(),
	ChannelNamePattern: z
		.string()
		.trim()
		.min(1, "Enter a channel name pattern.")
		.refine((pattern) => pattern.includes("{number}") || pattern.includes("{id}"), {
			error: "Include {number} or {id}, so each incident gets its own channel.",
		}),
});

export type SlackIncidentSettings = z.infer<typeof slackIncidentSettingsSchema>;

const defaultSettings: SlackIncidentSettings = {
	AnnouncementChannelID: "",
	ChannelNamePattern: "inc-{number}",
};

export const slackIncidentSettings: IntegrationSettingsDefinition<SlackIncidentSettings> = {
	schema: slackIncidentSettingsSchema,

	read: (userSettings) => {
		const incidents = readSettingsObject(userSettings.incidents);
		return {
			AnnouncementChannelID: readString(
				incidents.announcement_channel_id,
				defaultSettings.AnnouncementChannelID
			),
			ChannelNamePattern: readString(
				incidents.channel_name_pattern,
				defaultSettings.ChannelNamePattern
			),
		};
	},

	// The incidents settings are written whole: the backend rejects keys it doesn't know.
	write: (values, userSettings) => {
		return {
			...userSettings,
			incidents: {
				announcement_channel_id: values.AnnouncementChannelID,
				channel_name_pattern: values.ChannelNamePattern,
			},
		};
	},
};
