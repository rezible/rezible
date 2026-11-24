import { expect, test } from "bun:test";
import type { InvestigationBudget } from "$lib/api";
import { budgetUsageMessage, budgetUsedMessage } from "./budget";

const october = (usedTokens: number, exhausted: boolean): InvestigationBudget => ({
	usedTokens,
	budgetTokens: 50_000_000,
	periodStart: "2026-10-01T00:00:00Z",
	resetsAt: "2026-11-01T00:00:00Z",
	exhausted,
});

test("the budget's line is shown only while it is used", () => {
	expect(budgetUsedMessage(undefined)).toBeUndefined();
	expect(budgetUsedMessage(october(12_400_000, false))).toBeUndefined();

	const used = budgetUsedMessage(october(50_000_000, true));
	expect(used).toContain("October");
	expect(used).toContain("1 November at 00:00 UTC");
});

test("the settings line states usage of the month", () => {
	const usage = budgetUsageMessage(october(12_400_000, false));

	for (const part of ["12.4M of 50M", "October", "25%", "1 November at 00:00 UTC"]) {
		expect(usage).toContain(part);
	}
});
