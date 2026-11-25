import { describe, expect, test } from "bun:test";

import {
	alertmanagerSettings,
	defaultEnvironmentLabels,
	defaultServiceLabels,
	routingExample,
} from "./alertmanagerSettings";

const fieldError = (serviceLabels: string, environmentLabels = "", segmentLabels = "") => {
	const result = alertmanagerSettings.schema.safeParse({ serviceLabels, environmentLabels, segmentLabels });
	if (result.success) {
		return undefined;
	}
	return result.error.issues.at(0)?.message;
};

describe("alertmanager service labels", () => {
	test("missing settings show the backend defaults", () => {
		const read = alertmanagerSettings.read({});
		expect(read.serviceLabels).toBe(defaultServiceLabels.join(", "));
		expect(read.environmentLabels).toBe(defaultEnvironmentLabels.join(", "));
		expect(read.segmentLabels).toBe("");
	});

	test("a saved empty list stays empty", () => {
		const read = alertmanagerSettings.read({ service_labels: [], environment_labels: [] });
		expect(read.serviceLabels).toBe("");
		expect(read.environmentLabels).toBe("");
	});

	test("saving writes ordered lists and keeps other settings", () => {
		const values = {
			serviceLabels: "job,\n service  app",
			environmentLabels: "cluster env",
			segmentLabels: "region",
		};
		const saved = alertmanagerSettings.write(values, { other: true });
		expect(saved).toEqual({
			other: true,
			service_labels: ["job", "service", "app"],
			environment_labels: ["cluster", "env"],
			segment_labels: ["region"],
		});
	});

	test("saving an empty field turns that lookup off", () => {
		const values = { serviceLabels: " ", environmentLabels: "", segmentLabels: "" };
		expect(alertmanagerSettings.write(values, {})).toEqual({
			service_labels: [],
			environment_labels: [],
			segment_labels: [],
		});
	});

	test("duplicate and invalid label names are rejected before saving", () => {
		expect(fieldError("service, app")).toBeUndefined();
		expect(fieldError("")).toBeUndefined();
		expect(fieldError("service, service")).toBeDefined();
		expect(fieldError("service, app.name")).toBeDefined();
		expect(fieldError("1service")).toBeDefined();
		expect(fieldError("service", "env, env")).toBeDefined();
		expect(fieldError("service", "env", "region, region")).toBeDefined();
	});
});

describe("alertmanager routing example", () => {
	test("fills in the webhook URL once generated", () => {
		const url = "https://api.test/webhooks/alertmanager/token";
		expect(routingExample(url)).toContain(`- url: ${url}`);
		expect(routingExample()).toContain("- url: <webhook url>");
	});

	test("routes production alerts to Rezible first and keeps the old tree's receiver for every alert", () => {
		const example = routingExample();
		expect(example).toContain("send_resolved: true");
		expect(example).toContain("max_alerts: 0");
		const rezibleRoute = example.indexOf("- receiver: rezible");
		const previousRoot = example.lastIndexOf("- receiver: existing-default");
		expect(rezibleRoute).toBeGreaterThan(-1);
		expect(previousRoot).toBeGreaterThan(rezibleRoute);
		const rezibleRouteText = example.slice(rezibleRoute, previousRoot);
		expect(rezibleRouteText).toContain(`- environment="production"`);
		expect(rezibleRouteText).toContain("continue: true");
		expect(example.slice(previousRoot)).not.toContain("matchers");
	});
});
