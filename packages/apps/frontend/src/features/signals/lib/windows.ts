import type { AlertInstanceAttributes } from "$lib/api";
import { formatTime } from "$lib/time";

function windowEndLabel(reason: AlertInstanceAttributes["endReason"]) {
	switch (reason) {
		case "resolved":
			return "Resolved";
		case "superseded":
			return "Superseded";
		case "timeout":
			return "Timed out without a notification";
		default:
			return "Ended";
	}
}

/** When a firing window fired, and whether and how it ended. */
export function windowDescription(window: AlertInstanceAttributes) {
	const fired = `Fired ${formatTime(window.firedAt).absolute}`;
	if (!window.endedAt) {
		return `${fired} · Still firing`;
	}
	return `${fired} · ${windowEndLabel(window.endReason)} ${formatTime(window.endedAt).absolute}`;
}
