import { resolve } from "$app/paths";

/** The proposed matches, led by one proposal in any status. */
export function proposedMatchPath(proposalId: string): string {
	const matchesPath = resolve("/system/[[view=systemView]]", { view: "matches" });
	const query = new URLSearchParams({ proposal: proposalId });
	return `${matchesPath}?${query.toString()}`;
}
