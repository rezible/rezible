import { expect, test } from "bun:test";
import { fitLabel, labelWidth, SYSTEM_LABEL_FONT } from "../label-measure";

test("fitLabel keeps the font's size when the label fits", () => {
	const fitted = fitLabel("Stripe", SYSTEM_LABEL_FONT, 400);
	expect(fitted.size).toBe(SYSTEM_LABEL_FONT.size);
	expect(fitted.lines).toEqual(["Stripe"]);
});

test("fitLabel wraps before it shrinks, then shrinks so no line is wider than the box", () => {
	const wrapped = fitLabel(
		"Payments Gateway",
		SYSTEM_LABEL_FONT,
		labelWidth("Payments", SYSTEM_LABEL_FONT) + 1
	);
	expect(wrapped.size).toBe(SYSTEM_LABEL_FONT.size);
	expect(wrapped.lines).toEqual(["Payments", "Gateway"]);

	const large = { ...SYSTEM_LABEL_FONT, size: 42 };
	const shrunk = fitLabel("SendGrid", large, 80);
	expect(shrunk.size).toBeLessThan(42);
	expect(shrunk.lines).toEqual(["SendGrid"]);
	expect(labelWidth("SendGrid", { ...large, size: shrunk.size })).toBeLessThanOrEqual(80.001);
});
