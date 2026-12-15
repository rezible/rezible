/** How a map label is set: its size in map units, weight, tracking in em, and whether it is uppercased. */
export type LabelFont = {
	readonly size: number;
	readonly weight: number;
	readonly letterSpacing: number;
	readonly uppercase: boolean;
};

/** A card's name: 16px medium. */
export const CARD_LABEL_FONT: LabelFont = { size: 16, weight: 500, letterSpacing: 0, uppercase: false };

/** A system region's name at zoom 1: 13px semibold uppercase. */
export const SYSTEM_LABEL_FONT: LabelFont = { size: 13, weight: 600, letterSpacing: 0.06, uppercase: true };

/** A landscape region's name at zoom 1: as a system's, more widely tracked. */
export const LANDSCAPE_LABEL_FONT: LabelFont = { ...SYSTEM_LABEL_FONT, letterSpacing: 0.14 };

/** The widest a card or region grows to fit its name; longer names wrap. */
export const MAX_LABEL_BOX_WIDTH = 240;

/** A label broken into at most two lines; the second holds the rest of the text and truncates. */
export type MeasuredLabel = {
	readonly lines: readonly string[];
	/** The widest line, at most the available width. */
	readonly width: number;
};

const FONT_FAMILY = '"Inter Variable", "Inter", ui-sans-serif, system-ui, sans-serif';
/** Widths are measured at this size and scaled, so one measurement serves every zoom. */
const REFERENCE_SIZE = 100;
/** Average advance per character, in em, where no canvas can measure (tests, server rendering). */
const ESTIMATED_ADVANCE = 0.56;
const ESTIMATED_UPPERCASE_ADVANCE = 0.68;

let context: CanvasRenderingContext2D | null | undefined;
const referenceWidths = new Map<string, number>();

function canvasContext(): CanvasRenderingContext2D | null {
	if (context === undefined) {
		context = typeof document === "undefined" ? null : document.createElement("canvas").getContext("2d");
	}
	return context;
}

/** The text's width at the reference size, without tracking. */
function referenceWidth(text: string, font: LabelFont): number {
	const key = `${font.weight}:${text}`;
	const cached = referenceWidths.get(key);
	if (cached !== undefined) {
		return cached;
	}

	const canvas = canvasContext();
	if (!canvas) {
		const advance = font.uppercase ? ESTIMATED_UPPERCASE_ADVANCE : ESTIMATED_ADVANCE;
		return text.length * advance * REFERENCE_SIZE;
	}

	canvas.font = `${font.weight} ${REFERENCE_SIZE}px ${FONT_FAMILY}`;
	const width = canvas.measureText(text).width;
	// Until the web font loads, the canvas measures a fallback face; measure again once it has.
	if (document.fonts?.status === "loaded") {
		referenceWidths.set(key, width);
	}
	return width;
}

/** The rendered width of a single line of text in the font. */
export function labelWidth(text: string, font: LabelFont): number {
	const shown = font.uppercase ? text.toUpperCase() : text;
	const tracking = shown.length * font.letterSpacing * font.size;
	return (referenceWidth(shown, font) * font.size) / REFERENCE_SIZE + tracking;
}

/**
 * Breaks a label into the words that fit on a first line of `maxWidth` and the rest on a second. A first
 * word wider than the line stands alone and truncates.
 */
export function measureLabel(text: string, font: LabelFont, maxWidth: number): MeasuredLabel {
	const fullWidth = labelWidth(text, font);
	if (fullWidth <= maxWidth) {
		return { lines: [text], width: fullWidth };
	}

	const words = text.split(/\s+/).filter((word) => word.length > 0);
	let firstLine = words[0] ?? text;
	let used = 1;
	while (used < words.length) {
		const candidate = `${firstLine} ${words[used]}`;
		if (labelWidth(candidate, font) > maxWidth) {
			break;
		}
		firstLine = candidate;
		used += 1;
	}

	const rest = words.slice(used).join(" ");
	if (!rest) {
		return { lines: [firstLine], width: maxWidth };
	}

	const widest = Math.max(labelWidth(firstLine, font), labelWidth(rest, font));
	return { lines: [firstLine, rest], width: Math.min(widest, maxWidth) };
}

/** A label at the size it is drawn, broken into lines that each fit the available width. */
export type FittedLabel = MeasuredLabel & {
	/** The font size the lines were measured at; at most the requested size. */
	readonly size: number;
};

/**
 * Sets a label at the font's size, or smaller when a line would not fit `maxWidth`, so no line truncates. A
 * box sized from the label at its full size keeps that size; a box drawn smaller on screen than its label
 * shrinks the label rather than cutting it.
 */
export function fitLabel(text: string, font: LabelFont, maxWidth: number): FittedLabel {
	let size = font.size;
	// Widths grow linearly with the size, so each pass scales the widest line to fit; rewrapping at the new
	// size can only narrow the lines, and a few passes settle.
	for (let pass = 0; pass < 4; pass += 1) {
		const sized = { ...font, size };
		const measured = measureLabel(text, sized, maxWidth);
		const widest = Math.max(...measured.lines.map((line) => labelWidth(line, sized)));
		if (widest <= maxWidth || maxWidth <= 0) {
			return { ...measured, size };
		}
		size = (size * maxWidth) / widest;
	}

	const sized = { ...font, size };
	return { ...measureLabel(text, sized, maxWidth), size };
}
