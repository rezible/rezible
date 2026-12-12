import type { ChangeProposalAttributes, RuntimeChangeAttributes } from "$lib/api";

export type ProposalStateFilter = "all" | ChangeProposalAttributes["state"];

export const proposalStateFilters: { value: ProposalStateFilter; label: string }[] = [
	{ value: "all", label: "All" },
	{ value: "open", label: "Open" },
	{ value: "merged", label: "Merged" },
	{ value: "closed", label: "Closed" },
];

export const proposalStateLabel = (attrs: ChangeProposalAttributes): string => {
	if (attrs.state === "open" && attrs.isDraft) return "Draft";
	return { open: "Open", merged: "Merged", closed: "Closed" }[attrs.state];
};

export const linkCountLabel = (count: number, noun: string): string => {
	if (count === 0) return `No linked ${noun}s`;
	return `${count} linked ${noun}${count === 1 ? "" : "s"}`;
};

export const runtimeChangePlace = (
	attrs: Pick<RuntimeChangeAttributes, "environmentName" | "segmentName">
) => (attrs.segmentName ? `${attrs.environmentName} / ${attrs.segmentName}` : attrs.environmentName);

export const formatChangeTime = (value: string): string =>
	new Intl.DateTimeFormat(undefined, {
		month: "short",
		day: "numeric",
		hour: "numeric",
		minute: "2-digit",
	}).format(new Date(value));

/** The change shown in the detail sheet. */
export type ChangeSelection = { kind: "proposal" | "runtime"; id: string };

export const matchMethodLabel = (method: string): string =>
	({
		compare_range: "PR in deployed commit range",
		exact_sha: "Deployed commit",
		window_fallback: "Merged since the previous deployment",
	})[method] ?? method;

export const linkageCoverageLabel = (coverage: string | undefined): string | undefined => {
	if (!coverage) return undefined;
	return (
		{
			complete: "Complete",
			partial_no_previous_deploy: "Partial: no previous deployment",
			partial_no_revision: "Partial: revision unknown",
			partial_uninstalled: "Partial: comparison unavailable",
			partial_truncated: "Partial: incomplete commit comparison",
			rollback: "Rollback",
		} as Record<string, string>
	)[coverage];
};
