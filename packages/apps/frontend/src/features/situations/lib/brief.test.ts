import { expect, test } from "bun:test";
import type {
	AgentProviderRead,
	AgentProviderReadItem,
	InvestigationReportAttributes,
	SituationBrief,
	SituationBriefDeployment,
	SituationBriefService,
} from "$lib/api";
import { briefSections, changesState, checkedState, unseenState, type BriefLoad } from "./brief";

const service = (
	id: string,
	name: string,
	overrides: Partial<SituationBriefService> = {}
): SituationBriefService => ({
	entityId: id,
	displayName: name,
	unconfirmedMatches: [],
	...overrides,
});

const deployment = (
	id: string,
	overrides: Partial<SituationBriefDeployment> = {}
): SituationBriefDeployment => ({
	id,
	deployedAt: "2026-10-15T09:30:00Z",
	afterOpened: false,
	environment: { id: "production", displayName: "Production" },
	environmentScopeRelation: "same",
	status: "succeeded",
	sha: "4f1c0d9e8b7a6f5e4d3c",
	version: "",
	url: "",
	latestEvidenceId: `${id}-evidence`,
	repositoryName: "acme/checkout",
	mergedChangesUnlinked: "",
	mergedChanges: [],
	mergedChangesCut: false,
	linkageCoverage: "",
	...overrides,
});

const brief = (overrides: Partial<SituationBrief> = {}): SituationBrief => ({
	services: [service("checkout", "checkout-api")],
	environment: { id: "production", displayName: "Production" },
	segments: [],
	changes: {
		available: true,
		unavailableReason: "",
		start: "2026-10-14T10:00:00Z",
		openedAt: "2026-10-15T10:00:00Z",
		end: "2026-10-15T12:00:00Z",
		services: [
			{
				serviceId: "checkout",
				unavailableReason: "",
				deployments: [],
				otherEnvironments: [],
				limits: [],
			},
		],
	},
	unseen: [
		{
			kind: "not_read",
			text: "Rezible reads only each alert's own metric, not other metrics or traces.",
		},
	],
	...overrides,
});

const loaded = (value: SituationBrief): BriefLoad => ({ kind: "loaded", brief: value });

const report = (overrides: Partial<InvestigationReportAttributes> = {}) =>
	({
		text: "",
		summary: "",
		nextChecks: [],
		references: [],
		...overrides,
	}) as InvestigationReportAttributes;

test("briefSections lists the interpretation, observations, services, changes, what was checked and what cannot be seen, in order", () => {
	const sections = briefSections({ kind: "loading" }, undefined);

	expect(sections.map((section) => section.kind)).toEqual([
		"interpretation",
		"observations",
		"services",
		"changes",
		"checked",
		"unseen",
	]);
});

test("the interpretation shows the latest report's next checks, at most three", () => {
	const nextChecks = [
		{ check: "Open the checkout dashboard", reason: "Rezible does not read metrics." },
		{ check: "Ask the payments on-call", reason: "Its timeouts started first." },
		{ check: "Check the pool size", reason: "It changed in the deployment." },
		{ check: "A fourth", reason: "Never shown." },
	];

	const [interpretation] = briefSections(loaded(brief()), report({ nextChecks }));
	const [withoutReport] = briefSections(loaded(brief()), undefined);
	const [withoutChecks] = briefSections(loaded(brief()), report());

	expect(
		interpretation.kind === "interpretation" && interpretation.nextChecks.map((next) => next.check)
	).toEqual(["Open the checkout dashboard", "Ask the payments on-call", "Check the pool size"]);
	expect(withoutReport.kind === "interpretation" && withoutReport.nextChecks).toEqual([]);
	expect(withoutChecks.kind === "interpretation" && withoutChecks.nextChecks).toEqual([]);
});

test("changesState: loading and a failed load", () => {
	expect(changesState({ kind: "loading" })).toEqual({ kind: "loading" });
	expect(changesState({ kind: "error" })).toEqual({ kind: "error" });
});

test("changesState: a situation without services says so", () => {
	const state = changesState(loaded(brief({ services: [] })));

	expect(state).toEqual({ kind: "no_services" });
});

test("changesState: no integration reports deployments", () => {
	const value = brief();
	value.changes = {
		...value.changes,
		available: false,
		unavailableReason: "no deployments integration installed",
		services: [],
	};

	const state = changesState(loaded(value));

	expect(state).toMatchObject({ kind: "not_reported", reason: "no deployments integration installed" });
});

test("changesState: nothing found says over which window", () => {
	const state = changesState(loaded(brief()));

	expect(state.kind).toBe("nothing_found");
	if (state.kind === "nothing_found") {
		expect(state.window.start).toBe("2026-10-14T10:00:00Z");
		expect(state.window.end).toBe("2026-10-15T12:00:00Z");
		expect(state.services.map((listed) => listed.name)).toEqual(["checkout-api"]);
	}
});

test("changesState: a service whose changes could not be loaded says so, rather than that nothing was found", () => {
	const value = brief();
	value.changes.services = [
		{
			serviceId: "checkout",
			unavailableReason: "This service's deployments could not be loaded.",
			deployments: [],
			otherEnvironments: [],
			limits: [],
		},
	];

	const state = changesState(loaded(value));

	expect(state.kind).toBe("deployments");
	expect(state.kind === "deployments" && state.services[0].unavailableReason).toBeTruthy();
});

test("changesState: deployments link to their source, else their evidence, and say why changes are unlinked", () => {
	const value = brief({
		services: [
			service("checkout", "checkout-api", {
				unconfirmedMatches: [
					{
						proposalId: "proposal",
						value: "checkout",
						entityId: "other",
						displayName: "checkout",
						rationale: "`checkout` and `checkout-api` differ only by the generic term `api`",
					},
				],
			}),
			service("payments", "payments-api"),
		],
	});
	value.changes.services = [
		{
			serviceId: "checkout",
			unavailableReason: "",
			deployments: [
				deployment("after", {
					afterOpened: true,
					url: "https://ci.example/runs/2",
					version: "checkout-api@2042",
				}),
				deployment("before", {
					latestEvidenceId: "evidence",
					mergedChanges: [
						{
							id: "change",
							number: 42,
							title: "Lower the payments timeout",
							author: "alice",
							mergedAt: "2026-10-15T09:00:00Z",
							url: "https://forge.example/acme/checkout/pull/42",
							link: "exact_sha",
						},
					],
				}),
				deployment("unlinked", { mergedChangesUnlinked: "no_repository" }),
			],
			otherEnvironments: [],
			limits: [],
		},
		{ serviceId: "payments", unavailableReason: "", deployments: [], otherEnvironments: [], limits: [] },
	];

	const state = changesState(loaded(value));

	expect(state.kind).toBe("deployments");
	if (state.kind !== "deployments") {
		return;
	}
	const [checkout, payments] = state.services;
	expect(checkout.unconfirmedMatches.map((match) => match.label)).toEqual([
		"May also be checkout (unconfirmed)",
	]);
	const [after, before, unlinked] = checkout.deployments;
	expect(after.afterOpened).toBe(true);
	expect(after.title).toBe("checkout-api@2042");
	expect(after.link).toEqual({ kind: "url", href: "https://ci.example/runs/2" });
	expect(before.link).toEqual({ kind: "evidence", evidenceId: "evidence" });
	expect(before.mergedChanges[0].detail).toBe("#42 by alice");
	expect(before.unlinkedReason).toBeUndefined();
	expect(unlinked.link).toEqual({ kind: "evidence", evidenceId: "unlinked-evidence" });
	expect(unlinked.unlinkedReason).toBeDefined();
	expect(payments.deployments).toEqual([]);
});

test("changesState states each deployment's environment scope and lists other environments apart", () => {
	const value = brief();
	value.changes.services = [
		{
			serviceId: "checkout",
			unavailableReason: "",
			deployments: [
				deployment("same", { segment: { id: "cell-3", path: ["EU", "Cell 3"] } }),
				deployment("unsegmented", { environmentScopeRelation: "may_overlap" }),
				deployment("us", {
					segment: { id: "us", path: ["US"] },
					environmentScopeRelation: "other_segment",
				}),
			],
			otherEnvironments: [
				deployment("staging", {
					environment: { id: "staging", displayName: "Staging" },
					environmentScopeRelation: "different",
				}),
			],
			limits: [],
		},
	];

	const state = changesState(loaded(value));

	expect(state.kind).toBe("deployments");
	if (state.kind !== "deployments") {
		return;
	}
	const [checkout] = state.services;
	expect(checkout.deployments.map((listed) => [listed.environmentScope, listed.relationLabel])).toEqual([
		["Production · EU / Cell 3", undefined],
		["Production · segment not stated", "May overlap"],
		["Production · US", "Other segment"],
	]);
	expect(
		checkout.otherEnvironments.map((listed) => [listed.environmentScope, listed.relationLabel])
	).toEqual([["Staging", undefined]]);
});

test("changesState lists a service whose only deployments are in other environments", () => {
	const value = brief();
	value.changes.services = [
		{
			serviceId: "checkout",
			unavailableReason: "",
			deployments: [],
			otherEnvironments: [deployment("staging", { environmentScopeRelation: "different" })],
			limits: [],
		},
	];

	expect(changesState(loaded(value)).kind).toBe("deployments");
});

test("checkedState lists the latest report's provider reads in citation order with their highlighted items", () => {
	const read = (id: string, toolName: string, highlight: AgentProviderReadItem[]): AgentProviderRead => ({
		id,
		attributes: {
			toolName,
			integrationProvider: "provider-a",
			integrationDisplayName: "Logs",
			subjectName: "checkout-api",
			start: "2026-10-15T09:00:00Z",
			end: "2026-10-15T10:00:00Z",
			query: '{service="checkout-api"}',
			limits: [],
			sourceUrl: "https://logs.example/explore",
			status: "succeeded",
			highlight,
			highlightPrunedAt: null,
		},
	});
	const search = read("search", "search_logs", [
		{
			ref: "2",
			time: "2026-10-15T09:59:00Z",
			text: "upstream timeout",
			labels: { service: "checkout-api", pod: "a" },
			count: 3,
		},
	]);
	const count = read("count", "count_logs", [
		{ ref: "7", time: "2026-10-15T09:30:00Z", value: 12, labels: {}, count: 1 },
	]);
	const withReads = report({
		references: [
			{ id: "evidence", kind: "knowledge_evidence" },
			{ id: "search", kind: "provider_read", providerRead: search },
			{ id: "count", kind: "provider_read", providerRead: count },
		],
	});

	expect(checkedState(undefined)).toEqual({ kind: "no_report" });
	expect(checkedState(report({ references: [{ id: "evidence", kind: "knowledge_evidence" }] }))).toEqual({
		kind: "none_cited",
	});
	const shared = {
		subjectName: "checkout-api",
		integration: "Logs",
		range: expect.any(String),
		query: '{service="checkout-api"}',
		limits: [],
		sourceUrl: "https://logs.example/explore",
		sourceLabel: "Open in Logs",
		failed: false,
		highlightRemoved: false,
	};
	const state = checkedState(withReads);
	// The views carry nothing to expand: only what is shown.
	expect(state.kind === "reads" && state.reads).toEqual([
		{
			id: "search",
			number: 2,
			read: {
				...shared,
				label: "Log search",
				highlight: [
					{
						key: "2",
						time: "2026-10-15T09:59:00Z",
						content: "upstream timeout",
						labels: ["pod=a", "service=checkout-api"],
						repeats: "×3",
					},
				],
			},
		},
		{
			id: "count",
			number: 3,
			read: {
				...shared,
				label: expect.any(String),
				highlight: [
					{ key: "7", time: "2026-10-15T09:30:00Z", content: "12", labels: [], repeats: undefined },
				],
			},
		},
	]);
});

test("unseenState lists every entry, and is unavailable when the brief is", () => {
	const value = brief({
		unseen: [
			{ kind: "source_unavailable", text: "Logs cannot be read: no logs integration installed." },
			{
				kind: "not_read",
				text: "Rezible reads only each alert's own metric, not other metrics or traces.",
			},
		],
	});

	const state = unseenState(loaded(value));

	expect(state.kind === "entries" && state.entries.map((entry) => entry.kind)).toEqual([
		"source_unavailable",
		"not_read",
	]);
	expect(unseenState({ kind: "error" })).toEqual({ kind: "error" });
});
