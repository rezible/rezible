/**
 * Safe return-location storage for authentication recovery.
 *
 * The last valid product location, with its query, is kept in sessionStorage so a user who signs in, or
 * re-authenticates mid-session, lands back where they were. Stored locations are validated before use; anything
 * invalid or unsafe falls back to the dashboard.
 */
const returnLocationSessionStorageKey = "rezible.return-location";

const LoginEndpoint = "/api/auth/login";

const matchesPathPrefix = (path: string, prefix: string): boolean =>
	path === prefix || path.startsWith(`${prefix}/`);

export const isSafeReturnLocation = (location: string | null): location is string => {
	if (!location) return false;
	if (/[\u0000-\u001f\u007f\\]/.test(location)) return false;
	if (!location.startsWith("/") || location.startsWith("//")) return false;
	const queryOrFragment = location.search(/[?#]/);
	const rawPath = queryOrFragment === -1 ? location : location.slice(0, queryOrFragment);
	if (rawPath.includes("//") || /%2f|%5c/i.test(rawPath)) return false;
	if (rawPath.split("/").some((segment) => /^(\.|%2e){1,2}$/i.test(segment))) return false;
	const lowerPath = rawPath.toLowerCase();
	if (matchesPathPrefix(lowerPath, "/api") || matchesPathPrefix(lowerPath, "/login")) return false;
	return true;
};

export const recordReturnLocation = (location: string | null) => {
	if (!isSafeReturnLocation(location)) return;
	try {
		sessionStorage.setItem(returnLocationSessionStorageKey, location);
	} catch {}
};

/** The saved return location without removing it; null when none is saved or it is unsafe. */
const readReturnLocation = (): string | null => {
	try {
		const stored = sessionStorage.getItem(returnLocationSessionStorageKey);
		if (isSafeReturnLocation(stored)) return stored;
	} catch {} // storage unavailable; the dashboard fallback applies
	return null;
};

/** The saved return location, removing it; null when none is saved or it is unsafe. */
export const consumeReturnLocation = (): string | null => {
	try {
		const stored = sessionStorage.getItem(returnLocationSessionStorageKey);
		sessionStorage.removeItem(returnLocationSessionStorageKey);
		if (isSafeReturnLocation(stored)) return stored;
	} catch {} // storage unavailable; the dashboard fallback applies
	return null;
};

/** Where signing in starts, returning to the saved location afterwards, or to the dashboard without one. */
export const loginUrl = (): string => {
	const returnTo = readReturnLocation();
	return returnTo ? `${LoginEndpoint}?return_to=${encodeURIComponent(returnTo)}` : LoginEndpoint;
};
