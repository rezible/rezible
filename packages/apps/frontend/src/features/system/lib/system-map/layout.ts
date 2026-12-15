import type { Box } from "./geometry";
import { entityLabel } from "./labels";
import {
	CARD_LABEL_FONT,
	LANDSCAPE_LABEL_FONT,
	labelWidth,
	MAX_LABEL_BOX_WIDTH,
	measureLabel,
	SYSTEM_LABEL_FONT,
	type LabelFont,
} from "./label-measure";
import type { RegionLevel, StructureNode, StructureTree } from "./structure";

export const CARD_WIDTH = 200;
export const CARD_HEIGHT = 144;
export const REGION_PADDING = 32;
export const REGION_LABEL_HEIGHT = 40;
export const SIBLING_GAP = 40;
export const ROOT_GAP = 96;
export const MIN_REGION_WIDTH = 160;
/** A card's horizontal padding either side of its name. */
export const CARD_LABEL_PADDING = 16;

/**
 * Region names are drawn at a constant size on screen. Down to this zoom a region is wide and tall enough for
 * its name at that size; further out the name shrinks to fit rather than truncate.
 */
export const REGION_NAME_MIN_ZOOM = 0.25;
/** On-screen padding beside and above or below a region's name where it is drawn over the region. */
export const REGION_NAME_PADDING_X = 12;
export const REGION_NAME_PADDING_Y = 4;
/** The name's line height, in em. */
export const REGION_NAME_LINE_HEIGHT = 1.3;

export function regionLabelFont(level: RegionLevel): LabelFont {
	return level === "landscape" ? LANDSCAPE_LABEL_FONT : SYSTEM_LABEL_FONT;
}

/** At least `minWidth`, and wide enough for the label and its padding, up to `MAX_LABEL_BOX_WIDTH`. */
function labelledWidth(minWidth: number, label: string, font: LabelFont, padding: number): number {
	const fitted = Math.min(labelWidth(label, font) + 2 * padding, MAX_LABEL_BOX_WIDTH);
	return Math.max(minWidth, Math.ceil(fitted));
}

/** The box a region's centred name needs at `REGION_NAME_MIN_ZOOM`, in map units. */
function regionNameBox(label: string, level: RegionLevel): { width: number; height: number } {
	const scale = 1 / REGION_NAME_MIN_ZOOM;
	const font = regionLabelFont(level);
	const sized = { ...font, size: font.size * scale };
	const measured = measureLabel(label, sized, MAX_LABEL_BOX_WIDTH * scale);
	const width = measured.width + 2 * REGION_NAME_PADDING_X * scale;
	const height =
		measured.lines.length * sized.size * REGION_NAME_LINE_HEIGHT + 2 * REGION_NAME_PADDING_Y * scale;
	return { width: Math.ceil(width), height: Math.ceil(height) };
}

/** Absolute boxes for every region and card, and the extent of the whole map from the origin. */
export type MapLayout = {
	readonly boxes: ReadonlyMap<string, Box>;
	readonly width: number;
	readonly height: number;
};

/** A packed node or group: its size and the boxes inside it, relative to its own origin. */
type Packed = {
	width: number;
	height: number;
	boxes: Map<string, Box>;
};

function placeInto(target: Map<string, Box>, packed: Packed, x: number, y: number) {
	for (const [id, box] of packed.boxes) {
		target.set(id, { ...box, x: box.x + x, y: box.y + y });
	}
}

/** Fills rows left to right, top-aligned; the column count grows with the square root of the count. */
function packRows(items: readonly Packed[], gap: number): Packed {
	const columns = Math.max(1, Math.round(Math.sqrt(items.length * 1.2)));
	const boxes = new Map<string, Box>();
	let width = 0;
	let y = 0;

	for (let start = 0; start < items.length; start += columns) {
		const row = items.slice(start, start + columns);
		let x = 0;
		let rowHeight = 0;
		for (const item of row) {
			placeInto(boxes, item, x, y);
			x += item.width + gap;
			rowHeight = Math.max(rowHeight, item.height);
		}

		width = Math.max(width, x - gap);
		y += rowHeight + gap;
	}

	const height = items.length > 0 ? y - gap : 0;
	return { width, height, boxes };
}

function packNode(node: StructureNode): Packed {
	const label = entityLabel(node.entity);
	if (node.type === "card") {
		const width = labelledWidth(CARD_WIDTH, label, CARD_LABEL_FONT, CARD_LABEL_PADDING);
		const box = { x: 0, y: 0, width, height: CARD_HEIGHT };
		return { width, height: CARD_HEIGHT, boxes: new Map([[node.id, box]]) };
	}

	const content = packRows(node.children.map(packNode), SIBLING_GAP);
	const minWidth = labelledWidth(MIN_REGION_WIDTH, label, regionLabelFont(node.level), REGION_PADDING);
	const name = regionNameBox(label, node.level);
	const width = Math.max(minWidth, name.width, content.width + 2 * REGION_PADDING);
	let height = content.height + 2 * REGION_PADDING + REGION_LABEL_HEIGHT;
	// A region without children shows its name centred over the whole box, so the box holds the name.
	if (node.children.length === 0) {
		height = Math.max(height, name.height);
	}

	const boxes = new Map<string, Box>([[node.id, { x: 0, y: 0, width, height }]]);
	placeInto(boxes, content, REGION_PADDING, REGION_PADDING + REGION_LABEL_HEIGHT);
	return { width, height, boxes };
}

/** Packs the tree bottom-up; the same tree always produces the same boxes. */
export function layoutStructure(tree: StructureTree): MapLayout {
	const root = packRows(tree.roots.map(packNode), ROOT_GAP);
	return { boxes: root.boxes, width: root.width, height: root.height };
}
