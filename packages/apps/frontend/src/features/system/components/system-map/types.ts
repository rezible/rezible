import type { MapSelection } from "$features/system/lib/system-map/presentation";

export type SystemMapHandle = {
	fit(): void;
	recenter(): void;
	/**
	 * Moves the viewport to the target once the map is visible, measured and fitted, or at once when it already
	 * is. A newer reveal replaces a pending one; a target that is no longer drawn drops it.
	 */
	reveal(target: MapSelection): void;
	/** Drops a pending reveal. */
	cancelReveal(): void;
};
