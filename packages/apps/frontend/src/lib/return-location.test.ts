import { beforeEach, describe, expect, test } from "bun:test";

import { consumeReturnLocation, loginUrl, recordReturnLocation } from "./return-location";

const storage = new Map<string, string>();
globalThis.sessionStorage = {
	getItem: (key: string) => storage.get(key) ?? null,
	setItem: (key: string, value: string) => void storage.set(key, value),
	removeItem: (key: string) => void storage.delete(key),
} as Storage;

describe("loginUrl", () => {
	beforeEach(() => storage.clear());

	test("preserves a signed-out visitor's proposal link across sign-in retries until consumed", () => {
		const destination = "/system/changes?proposal=p-1";
		const expectedLoginUrl = "/api/auth/login?return_to=%2Fsystem%2Fchanges%3Fproposal%3Dp-1";

		recordReturnLocation(destination);
		expect(loginUrl()).toBe(expectedLoginUrl);
		expect(loginUrl()).toBe(expectedLoginUrl);

		expect(consumeReturnLocation()).toBe(destination);
		expect(loginUrl()).toBe("/api/auth/login");
	});

	test("an unsafe location leaves the dashboard default", () => {
		for (const location of [
			"//evil.example/path",
			"///evil.example/path",
			"/\\evil.example/path",
			"https://evil.example",
			"/api",
			"/api/auth/logout",
			"/login",
			"/login/callback?code=123",
			"/system/../api/auth/logout",
			"/%2f/evil.example",
			"/system//changes",
			"/\t/evil.example",
		]) {
			recordReturnLocation(location);
			expect(loginUrl()).toBe("/api/auth/login");
		}
	});
});
