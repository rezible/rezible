import { createQuery } from "@tanstack/svelte-query";
import { watch, type Getter } from "runed";
import { getAlertEpisodeOptions } from "$lib/api";
import { windowDescription } from "$features/signals/lib/windows";

/** How often an open detail refetches, so a window that ends while it is shown stops reading as firing. */
const EPISODE_POLL_INTERVAL_MS = 30_000;

export class AlertEpisodeDetailController {
	episodeId = $state<string>(null!);

	episodeQuery = createQuery(() => ({
		...getAlertEpisodeOptions({ path: { id: this.episodeId } }),
		enabled: !!this.episodeId,
		refetchInterval: EPISODE_POLL_INTERVAL_MS,
		refetchIntervalInBackground: false,
	}));

	/** The episode's firing windows, oldest fired first. */
	windows = $derived(
		(this.episodeQuery.data?.data.attributes.instances ?? []).map((instance, index) => ({
			key: instance.id,
			label: `Window ${index + 1}`,
			description: windowDescription(instance.attributes),
		}))
	);

	constructor(episodeIdFn: Getter<string>) {
		this.episodeId = episodeIdFn();
		watch(episodeIdFn, (id) => {
			this.episodeId = id;
		});
	}

	retry = () => {
		this.episodeQuery.refetch();
	};
}
