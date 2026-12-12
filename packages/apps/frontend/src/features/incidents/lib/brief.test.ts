import { expect, test } from "bun:test";
import type {
	IncidentBrief,
	IncidentBriefSituation,
	IncidentChange,
	SituationBriefDeployment,
} from "$lib/api";
import { changeRows, deploymentCandidates, pullRequestRows } from "./brief";

const deployment = (id: string, overrides: Partial<SituationBriefDeployment> = {}) =>
	({
		id,
		afterOpened: true,
		environmentScopeRelation: "same",
		version: `v${id}`,
		sha: "",
		...overrides,
	}) as SituationBriefDeployment;

const situation = (title: string, deployments: SituationBriefDeployment[], proposals: unknown[] = []) =>
	({
		outcomes: [],
		watches: [],
		summary: {
			situation: { title },
			learnings: [],
			proposals,
			brief: {
				services: [{ entityId: "checkout", displayName: "checkout", unconfirmedMatches: [] }],
				changes: { services: [{ serviceId: "checkout", deployments }] },
			},
		},
	}) as unknown as IncidentBriefSituation;

const linkedRuntimeChange = (id: string) =>
	({
		id: `link-${id}`,
		attributes: { role: "candidate", planned: false, note: "", createdAt: "", runtimeChange: { id } },
	}) as unknown as IncidentChange;

const brief = (situations: IncidentBriefSituation[], changes: IncidentChange[] = []) =>
	({
		situations,
		changes,
		actions: [],
		learnings: [],
		learningsCut: false,
		nextChecks: [],
	}) as IncidentBrief;

test("unlinked deployments that reached or may have reached the running copy are offered, each once", () => {
	const candidates = deploymentCandidates(
		brief(
			[
				situation("Checkout errors", [
					deployment("1"),
					deployment("2", { afterOpened: false }),
					deployment("3", { environmentScopeRelation: "may_overlap" }),
					deployment("4"),
					deployment("5", { environmentScopeRelation: "other_segment" }),
				]),
				situation("Checkout latency", [deployment("1")]),
			],
			[linkedRuntimeChange("4")]
		)
	);
	expect(candidates.map((candidate) => [candidate.changePointId, candidate.timing])).toEqual([
		["1", "after it opened"],
		["2", "before it opened"],
		["3", "after it opened, in a segment that may overlap"],
	]);
});

test("a fix linked to a proposal is planned, one linked to a runtime change applied", () => {
	const proposalFix = {
		id: "planned",
		attributes: {
			role: "fix",
			planned: true,
			note: "",
			createdAt: "",
			proposal: { id: "p", attributes: { number: 7, title: "Raise the timeout" } },
		},
	} as unknown as IncidentChange;
	const appliedFix = {
		id: "applied",
		attributes: {
			role: "fix",
			planned: false,
			note: "",
			createdAt: "",
			runtimeChange: {
				id: "c",
				attributes: {
					kind: "deployment",
					subjects: [{ displayName: "checkout" }],
					deployment: { revisionSha: "abcdef123" },
				},
			},
		},
	} as unknown as IncidentChange;
	const rows = changeRows(brief([], [proposalFix, appliedFix]));
	expect(rows.map((row) => [row.label, row.roleLabel])).toEqual([
		["#7 Raise the timeout", "Planned fix"],
		["deployment of checkout abcdef1", "Applied fix"],
	]);
});

test("a pull request two situations shipped is highlighted once, with its first files", () => {
	const proposal = {
		id: "p",
		number: 9,
		title: "Retry payments",
		url: "https://forge.example/p/9",
		changedFiles: ["a.go", "b.go", "c.go", "d.go"],
		totalFiles: 6,
	};
	const rows = pullRequestRows(brief([situation("a", [], [proposal]), situation("b", [], [proposal])]));
	expect(rows).toEqual([
		{
			id: "p",
			label: "#9 Retry payments",
			href: "https://forge.example/p/9",
			files: ["a.go", "b.go", "c.go"],
			moreFiles: 3,
		},
	]);
});
