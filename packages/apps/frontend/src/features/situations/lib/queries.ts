import type { ApiError } from "$lib/api";
import { isDefinitiveUnavailableError, SITUATION_POLL_INTERVAL_MS } from "./model";

/** Polls on the situation interval while the page is visible. */
export const situationPolling = {
	refetchInterval: SITUATION_POLL_INTERVAL_MS,
	refetchIntervalInBackground: false,
} as const;

/** Retries twice, unless the record is definitively unavailable. */
export function retryUnlessUnavailable(failureCount: number, error: ApiError) {
	return !isDefinitiveUnavailableError(error) && failureCount < 2;
}
