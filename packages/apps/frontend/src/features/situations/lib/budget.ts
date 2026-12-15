import type { InvestigationBudget } from "$lib/api";

const tokenFormat = new Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 });
const monthFormat = new Intl.DateTimeFormat("en", { month: "long", timeZone: "UTC" });
const dayFormat = new Intl.DateTimeFormat("en", { day: "numeric", timeZone: "UTC" });

/** The budget's month, such as "October". */
function budgetMonth(budget: InvestigationBudget) {
	return monthFormat.format(new Date(budget.periodStart));
}

/** When the budget resets, such as "1 November at 00:00 UTC". */
function budgetReset(budget: InvestigationBudget) {
	const resetsAt = new Date(budget.resetsAt);
	return `${dayFormat.format(resetsAt)} ${monthFormat.format(resetsAt)} at 00:00 UTC`;
}

/**
 * The one line shown in place of usable investigation controls while the budget is used, or undefined under
 * budget.
 */
export function budgetUsedMessage(budget: InvestigationBudget | undefined) {
	if (!budget?.exhausted) {
		return undefined;
	}
	return `This organization's investigation budget for ${budgetMonth(budget)} is used. It resets on ${budgetReset(budget)}.`;
}

/** The organization settings line, shown whatever the usage. */
export function budgetUsageMessage(budget: InvestigationBudget) {
	const used = tokenFormat.format(budget.usedTokens);
	const total = tokenFormat.format(budget.budgetTokens);
	const percent = Math.round((budget.usedTokens / budget.budgetTokens) * 100);
	return (
		`Investigation budget: ${used} of ${total} tokens used in ${budgetMonth(budget)} (${percent}%). ` +
		`Resets on ${budgetReset(budget)}. Investigations, questions and chat with the Rezible agent use it. ` +
		"When the budget is used up, situations are still raised and notified, but investigations do not run."
	);
}
