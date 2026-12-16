import { formatShortDateTime, formatTime } from "$lib/time";
import { TimestampNode } from "./timestamp-node";

/**
 * The timestamp node with a view matching the `Timestamp` component's `short` style: the short date and time, with
 * the full time and zone as its title. The text follows the time display settings while the view exists.
 */
export const TimestampExtension = TimestampNode.extend({
	addNodeView() {
		return ({ node }) => {
			const value: string = node.attrs.value;
			const dom = document.createElement("time");
			dom.dateTime = value;
			dom.className = "tabular-nums";

			const disposeDisplay = $effect.root(() => {
				$effect(() => {
					dom.textContent = formatShortDateTime(value);
					dom.title = formatTime(value);
				});
			});

			return {
				dom,
				update: (updatedNode) => {
					return updatedNode.type === node.type && updatedNode.attrs.value === value;
				},
				destroy: disposeDisplay,
			};
		};
	},
});
