import { expect, test } from "bun:test";
import type { JSONContent } from "@tiptap/core";
import { MarkdownManager } from "@tiptap/markdown";
import { getReadOnlyDocumentExtensions } from "@rezible/tiptap-extensions";
import { TIMESTAMP_NODE_NAME, TimestampNode } from "./timestamp-node";

const markdown = new MarkdownManager({ extensions: [...getReadOnlyDocumentExtensions(), TimestampNode] });

function timestampValues(content: JSONContent): string[] {
	const values: string[] = [];
	if (content.type === TIMESTAMP_NODE_NAME) {
		values.push(content.attrs?.value);
	}
	for (const child of content.content ?? []) {
		values.push(...timestampValues(child));
	}
	return values;
}

test("an instant in a paragraph becomes a timestamp node", () => {
	const doc = markdown.parse(
		"Alert fired at 2026-12-15T07:30:00Z and **cleared 2026-12-15T08:00:00+10:00**."
	);

	expect(timestampValues(doc)).toEqual(["2026-12-15T07:30:00Z", "2026-12-15T08:00:00+10:00"]);
});

test("invalid dates and bare clock times stay as text", () => {
	const doc = markdown.parse("Not 2026-13-45T07:30:00Z or 07:30Z.");

	expect(timestampValues(doc)).toEqual([]);
});

test("instants in code spans and code blocks stay as text", () => {
	const source = [
		"Run `since=2026-12-15T07:30:00Z` first.",
		"",
		"```",
		"2026-12-15T07:30:00Z start",
		"```",
	].join("\n");

	expect(timestampValues(markdown.parse(source))).toEqual([]);
});

test("serialising gives back the original Markdown", () => {
	const source = [
		"Alert fired at 2026-12-15T07:30:00Z, see `2026-12-15T07:30:00Z`.",
		"",
		"```",
		"2026-12-15T07:30:00Z start",
		"```",
	].join("\n");

	expect(markdown.serialize(markdown.parse(source))).toBe(source);
});
