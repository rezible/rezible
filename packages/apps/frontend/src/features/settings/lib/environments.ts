import type { Environment, EnvironmentSegment, UnresolvedEnvironmentAlias } from "$lib/api";

// Normalizes a reported value the way the backend matches it: lowercase letters and digits, other runs of
// characters as one dash, no dash at either end.
export function normalizeReportedValue(value: string) {
	return value
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "");
}

export function sortEnvironments(environments: Environment[]) {
	return environments.toSorted((a, b) => a.attributes.displayName.localeCompare(b.attributes.displayName));
}

export type UnresolvedResolution = "alias" | "set_default" | "none";

// How an admin can resolve an unresolved value: add it as an alias, set a default when events reported none,
// or neither when the value has no letter or digit, or is too long, to be an alias.
export function unresolvedResolution(unresolved: UnresolvedEnvironmentAlias): UnresolvedResolution {
	if (unresolved.value !== "") {
		return "alias";
	}
	if (unresolved.sample.trim() === "") {
		return "set_default";
	}
	return "none";
}

export type SegmentRow = { segment: EnvironmentSegment; depth: number };

// Orders an environment's segments as a tree: each segment after its parent, siblings by display name, with
// its depth below the top level.
export function segmentRows(segments: EnvironmentSegment[]): SegmentRow[] {
	const children = new Map<string | null, EnvironmentSegment[]>();
	for (const segment of segments) {
		const parentId = segment.attributes.parentId ?? null;
		const siblings = children.get(parentId) ?? [];
		siblings.push(segment);
		children.set(parentId, siblings);
	}

	const rows: SegmentRow[] = [];
	const visit = (parentId: string | null, depth: number) => {
		const siblings = children.get(parentId) ?? [];
		siblings.sort((a, b) => a.attributes.displayName.localeCompare(b.attributes.displayName));
		for (const segment of siblings) {
			rows.push({ segment, depth });
			visit(segment.id, depth + 1);
		}
	};
	visit(null, 0);
	return rows;
}
