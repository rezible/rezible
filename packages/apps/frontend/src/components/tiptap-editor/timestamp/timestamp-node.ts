import { mergeAttributes, Node } from "@tiptap/core";
import { findProseTimeCandidate, readProseTimeAtStart } from "$lib/time";

export const TIMESTAMP_NODE_NAME = "timestamp";

/**
 * An instant written as an RFC 3339 timestamp in Markdown prose. The tokenizer reads only at the start of the
 * remaining inline input, so timestamps inside code spans, which marked consumes whole, and code blocks, which are
 * never inline-tokenized, stay as text. Serialising writes back the original value.
 */
export const TimestampNode = Node.create({
	name: TIMESTAMP_NODE_NAME,
	group: "inline",
	inline: true,
	atom: true,
	selectable: false,

	addAttributes() {
		return {
			value: {
				default: null,
				parseHTML: (element) => element.getAttribute("datetime"),
				renderHTML: (attributes) => ({ datetime: attributes.value }),
			},
		};
	},

	parseHTML() {
		return [{ tag: "time[datetime]" }];
	},

	renderHTML({ node, HTMLAttributes }) {
		return ["time", mergeAttributes(HTMLAttributes, { class: "tabular-nums" }), node.attrs.value];
	},

	renderText({ node }) {
		return node.attrs.value;
	},

	markdownTokenName: TIMESTAMP_NODE_NAME,

	markdownTokenizer: {
		name: TIMESTAMP_NODE_NAME,
		level: "inline",
		start: findProseTimeCandidate,
		tokenize: (src) => {
			const value = readProseTimeAtStart(src);
			if (!value) {
				return undefined;
			}

			return { type: TIMESTAMP_NODE_NAME, raw: value, value };
		},
	},

	parseMarkdown: (token, helpers) => {
		return helpers.createNode(TIMESTAMP_NODE_NAME, { value: token.value });
	},

	renderMarkdown: (node) => {
		return node.attrs?.value ?? "";
	},
});
