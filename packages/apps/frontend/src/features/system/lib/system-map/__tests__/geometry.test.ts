import { describe, expect, test } from "bun:test";
import { connectionAnchors, REGION_RADIUS, regionPath, type Box, type ConnectionAnchor } from "../geometry";

const onSide = (box: Box, anchor: ConnectionAnchor) => {
	if (anchor.side === "left" || anchor.side === "right") {
		const x = anchor.side === "left" ? box.x : box.x + box.width;
		return anchor.x === x && anchor.y >= box.y && anchor.y <= box.y + box.height;
	}
	const y = anchor.side === "top" ? box.y : box.y + box.height;
	return anchor.y === y && anchor.x >= box.x && anchor.x <= box.x + box.width;
};

describe("connection anchors", () => {
	test("separates an opposing diagonal pair while keeping every end on its box edge", () => {
		const a: Box = { x: 0, y: 0, width: 200, height: 72 };
		const b: Box = { x: 300, y: 200, width: 200, height: 72 };
		const forward = connectionAnchors(a, b, true);
		const backward = connectionAnchors(b, a, true);

		expect(onSide(a, forward.source) && onSide(b, forward.target)).toBe(true);
		expect(onSide(b, backward.source) && onSide(a, backward.target)).toBe(true);
		expect(forward.source).not.toEqual(backward.target);
		expect(forward.target).not.toEqual(backward.source);
	});

	test("shifts the labels of an opposing pair to opposite sides and leaves a lone connection's in place", () => {
		const a: Box = { x: 0, y: 0, width: 200, height: 72 };
		const b: Box = { x: 300, y: 0, width: 200, height: 72 };
		const forward = connectionAnchors(a, b, true).separation;
		const backward = connectionAnchors(b, a, true).separation;

		expect(forward).not.toEqual({ x: 0, y: 0 });
		expect([forward.x + backward.x, forward.y + backward.y]).toEqual([0, 0]);
		expect(connectionAnchors(a, b, false).separation).toEqual({ x: 0, y: 0 });
	});
});

/** The corner points a path passes through, from its absolute M, H, V and A commands. */
const pathPoints = (path: string) => {
	const points: { x: number; y: number }[] = [];
	let x = 0;
	let y = 0;
	for (const [, command, args] of path.matchAll(/([MHVAZ])([^MHVAZ]*)/g)) {
		const values = args.trim().split(/\s+/).filter(Boolean).map(Number);
		if (command === "M") {
			[x, y] = values;
		} else if (command === "H") {
			[x] = values;
		} else if (command === "V") {
			[y] = values;
		} else if (command === "A") {
			[x, y] = values.slice(5);
		} else {
			continue;
		}
		points.push({ x, y });
	}
	return points;
};

const extent = (points: { x: number; y: number }[]) => ({
	left: Math.min(...points.map((point) => point.x)),
	top: Math.min(...points.map((point) => point.y)),
	right: Math.max(...points.map((point) => point.x)),
	bottom: Math.max(...points.map((point) => point.y)),
});

describe("region path", () => {
	test("spans exactly its box, with corners cut by the region radius", () => {
		const box: Box = { x: 40, y: 20, width: 600, height: 300 };
		const points = pathPoints(regionPath(box));

		expect(extent(points)).toEqual({ left: 40, top: 20, right: 640, bottom: 320 });
		expect(points).not.toContainEqual({ x: 40, y: 20 });
		expect(points).toContainEqual({ x: 40 + REGION_RADIUS, y: 20 });
		expect(points).toContainEqual({ x: 40, y: 20 + REGION_RADIUS });
	});

	test("shrinks the corners of a box smaller than two radii", () => {
		const box: Box = { x: 0, y: 0, width: 10, height: 6 };
		const points = pathPoints(regionPath(box));

		expect(extent(points)).toEqual({ left: 0, top: 0, right: 10, bottom: 6 });
		expect(points).toContainEqual({ x: 3, y: 0 });
		expect(points).toContainEqual({ x: 0, y: 3 });
	});
});
