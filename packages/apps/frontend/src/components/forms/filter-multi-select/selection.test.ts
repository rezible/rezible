import { expect, test } from "bun:test";
import { multiSelectSummary, toggleSelection } from "./selection";

const options = [
	{ value: "alert_instance", label: "Alert" },
	{ value: "deployment", label: "Deployment" },
	{ value: "incident", label: "Incident" },
];

test("multiSelectSummary names all, the one selected option, or how many are selected", () => {
	expect(multiSelectSummary([], options, "kinds")).toBe("All kinds");
	expect(multiSelectSummary(["deployment"], options, "kinds")).toBe("Deployment");
	expect(multiSelectSummary(["deployment", "incident"], options, "kinds")).toBe("2 kinds");
	expect(multiSelectSummary(["unknown"], options, "kinds")).toBe("unknown");
});

test("toggleSelection keeps the options' order", () => {
	expect(toggleSelection(["incident"], options, "alert_instance", true)).toEqual([
		"alert_instance",
		"incident",
	]);
	expect(toggleSelection(["alert_instance", "incident"], options, "alert_instance", false)).toEqual([
		"incident",
	]);
});
