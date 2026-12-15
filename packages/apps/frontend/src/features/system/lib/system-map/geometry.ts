export type Point = { x: number; y: number };

/** An absolute world-space rectangle. */
export type Box = { x: number; y: number; width: number; height: number };

export type BoxSide = "top" | "right" | "bottom" | "left";

export type ConnectionAnchor = Point & { side: BoxSide };

/**
 * Both ends, and the unit direction an opposed connection was slid along its sides; zero when not opposed.
 * Labels shift along it so the two labels of an opposed pair sit side by side.
 */
export type ConnectionAnchors = { source: ConnectionAnchor; target: ConnectionAnchor; separation: Point };

/** Separation between two connections that run in opposite directions between the same boxes. */
const OPPOSING_CONNECTION_OFFSET = 8;

const centre = (box: Box): Point => ({ x: box.x + box.width / 2, y: box.y + box.height / 2 });

function sideMidpoint(box: Box, side: BoxSide): Point {
	const middle = centre(box);
	if (side === "top") {
		return { x: middle.x, y: box.y };
	}
	if (side === "bottom") {
		return { x: middle.x, y: box.y + box.height };
	}
	if (side === "left") {
		return { x: box.x, y: middle.y };
	}
	return { x: box.x + box.width, y: middle.y };
}

const clamp = (value: number, min: number, max: number) => Math.min(Math.max(value, min), max);

/** Moves a point along a box side by a signed distance without leaving the side. */
function slideAlongSide(box: Box, side: BoxSide, point: Point, distance: number): Point {
	if (side === "left" || side === "right") {
		return { x: point.x, y: clamp(point.y + distance, box.y, box.y + box.height) };
	}
	return { x: clamp(point.x + distance, box.x, box.x + box.width), y: point.y };
}

/**
 * Attaches each end to the midpoint of the side of its box that faces the other box, chosen by the larger of
 * the horizontal and vertical centre distance. An opposed connection slides both ends along their sides
 * towards the right of its direction of travel, so the two directions of a pair separate.
 */
export function connectionAnchors(source: Box, target: Box, opposed: boolean): ConnectionAnchors {
	const from = centre(source);
	const to = centre(target);
	const dx = to.x - from.x;
	const dy = to.y - from.y;

	let sourceSide: BoxSide;
	let targetSide: BoxSide;
	let rightOfTravel: Point;
	if (Math.abs(dx) >= Math.abs(dy)) {
		sourceSide = dx >= 0 ? "right" : "left";
		targetSide = dx >= 0 ? "left" : "right";
		rightOfTravel = { x: 0, y: dx >= 0 ? 1 : -1 };
	} else {
		sourceSide = dy >= 0 ? "bottom" : "top";
		targetSide = dy >= 0 ? "top" : "bottom";
		rightOfTravel = { x: dy >= 0 ? -1 : 1, y: 0 };
	}

	let separation: Point = { x: 0, y: 0 };
	if (opposed) {
		separation = rightOfTravel;
	}
	// One component is zero; the other is the signed slide along both sides.
	const offset = (separation.x + separation.y) * OPPOSING_CONNECTION_OFFSET;

	const sourcePoint = slideAlongSide(source, sourceSide, sideMidpoint(source, sourceSide), offset);
	const targetPoint = slideAlongSide(target, targetSide, sideMidpoint(target, targetSide), offset);
	return {
		source: { ...sourcePoint, side: sourceSide },
		target: { ...targetPoint, side: targetSide },
		separation,
	};
}

/** The corner radius of a region outline, in map units. */
export const REGION_RADIUS = 8;

const round = (value: number) => Math.round(value * 100) / 100;

/** The region outline as a closed SVG path: the box with corners rounded by up to `REGION_RADIUS`. */
export function regionPath(box: Box): string {
	const radius = round(Math.min(REGION_RADIUS, box.width / 2, box.height / 2));
	const left = round(box.x);
	const top = round(box.y);
	const right = round(box.x + box.width);
	const bottom = round(box.y + box.height);
	const corner = (x: number, y: number) => `A ${radius} ${radius} 0 0 1 ${round(x)} ${round(y)}`;

	return [
		`M ${round(left + radius)} ${top}`,
		`H ${round(right - radius)}`,
		corner(right, top + radius),
		`V ${round(bottom - radius)}`,
		corner(right - radius, bottom),
		`H ${round(left + radius)}`,
		corner(left, bottom - radius),
		`V ${round(top + radius)}`,
		corner(left + radius, top),
		"Z",
	].join(" ");
}
