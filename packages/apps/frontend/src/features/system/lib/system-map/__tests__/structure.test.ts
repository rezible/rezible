import { describe, expect, test } from "bun:test";
import type { Box } from "../geometry";
import { MAX_LABEL_BOX_WIDTH } from "../label-measure";
import { CARD_WIDTH, layoutStructure, REGION_LABEL_HEIGHT, REGION_PADDING } from "../layout";
import {
	buildStructureTree,
	type StructureCard,
	type StructureNode,
	type StructureRegion,
} from "../structure";
import { largeFixture as largeFixtureGraph } from "$features/dev/views/system-map-fixture/large-fixture";
import { fullFixture as fullFixtureGraph } from "$features/dev/views/system-map-fixture/terrain-fixture";
import { withTestModel } from "./test-model";

const fullFixture = withTestModel(fullFixtureGraph);
const largeFixture = withTestModel(largeFixtureGraph);

type Outline = { id: string; children?: Outline[] };

const outline = (node: StructureNode): Outline => {
	if (node.type === "card") {
		return { id: node.id };
	}
	return { id: node.id, children: node.children.map(outline) };
};

const regions = (nodes: readonly StructureNode[]): StructureRegion[] =>
	nodes.flatMap((node) => (node.type === "region" ? [node, ...regions(node.children)] : []));

const cards = (nodes: readonly StructureNode[]): StructureCard[] =>
	nodes.flatMap((node) => (node.type === "card" ? [node] : cards(node.children)));

const overlaps = (a: Box, b: Box) =>
	a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;

/** Whether the child lies within the parent's padding and below its label band. */
const insideContent = (parent: Box, child: Box) =>
	child.x >= parent.x + REGION_PADDING &&
	child.y >= parent.y + REGION_PADDING + REGION_LABEL_HEIGHT &&
	child.x + child.width <= parent.x + parent.width - REGION_PADDING &&
	child.y + child.height <= parent.y + parent.height - REGION_PADDING;

describe("system map structure", () => {
	test("nests regions to any depth, from parentId, with parents outside the subset as roots", () => {
		const fulfilment = Array.from({ length: 12 }, (_, index) => ({
			id: `rt-fulfilment-${String(index + 1).padStart(2, "0")}`,
		}));

		expect(buildStructureTree(fullFixture).roots.map(outline)).toEqual([
			{
				id: "fn-discovery",
				children: [{ id: "sys-search", children: [{ id: "rt-search-api" }] }, { id: "rt-crawler" }],
			},
			{
				id: "fn-commerce",
				children: [
					{
						id: "sys-commerce-core",
						children: [
							{
								id: "sys-payments",
								children: [{ id: "rt-payment-service" }, { id: "rt-payment-worker" }],
							},
							// A container in a container is its own card, in the nearest region.
							{ id: "rt-checkout" },
							{ id: "rt-checkout-proxy" },
						],
					},
					{ id: "sys-fulfilment", children: fulfilment },
				],
			},
			{ id: "rt-legacy-cron" },
			{ id: "rt-reports" },
		]);
	});

	test("a card names its parent container, its other claims and its component count", () => {
		const byId = new Map(cards(buildStructureTree(fullFixture).roots).map((card) => [card.id, card]));

		expect(byId.get("rt-checkout-proxy")!.partOf?.id).toBe("rt-checkout");
		expect(byId.get("rt-checkout")!.partOf).toBeUndefined();
		expect(byId.get("rt-search-api")!.otherParentIds).toEqual(["sys-commerce-core"]);
		expect(byId.get("rt-checkout")!.implementationCount).toBe(2);
	});
});

describe("system map layout", () => {
	test("keeps children inside their region's content area without overlapping siblings", () => {
		const tree = buildStructureTree(fullFixture);
		const layout = layoutStructure(tree);
		const fulfilment = regions(tree.roots).find((region) => region.id === "sys-fulfilment")!;
		const parent = layout.boxes.get(fulfilment.id)!;
		const children = fulfilment.children.map((child) => layout.boxes.get(child.id)!);

		expect(children).toHaveLength(12);
		for (const child of children) {
			expect(insideContent(parent, child)).toBe(true);
		}
		for (const [index, child] of children.entries()) {
			for (const sibling of children.slice(index + 1)) {
				expect(overlaps(child, sibling)).toBe(false);
			}
		}
	});

	test("keeps every child inside its parent's content area", () => {
		const tree = buildStructureTree(largeFixture);
		const layout = layoutStructure(tree);
		const parents = regions(tree.roots);

		expect(parents.length).toBeGreaterThan(10);
		for (const parent of parents) {
			const parentBox = layout.boxes.get(parent.id)!;
			for (const child of parent.children) {
				expect(insideContent(parentBox, layout.boxes.get(child.id)!)).toBe(true);
			}
		}
	});

	test("widens a card to fit its name, up to the label width limit", () => {
		const tree = buildStructureTree(fullFixture);
		const card = cards(tree.roots)[0];
		const named = (name: string) => ({ ...card, entity: { ...card.entity, name } });
		const widthOf = (name: string) =>
			layoutStructure({ ...tree, roots: [named(name)] }).boxes.get(card.id)!.width;

		expect(widthOf("api")).toBe(CARD_WIDTH);
		expect(widthOf("a".repeat(22))).toBeGreaterThan(CARD_WIDTH);
		expect(widthOf("a".repeat(22))).toBeLessThan(MAX_LABEL_BOX_WIDTH);
		expect(widthOf("a".repeat(80))).toBe(MAX_LABEL_BOX_WIDTH);
	});
});
