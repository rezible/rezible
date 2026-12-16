import type { Content } from "@tiptap/core";
import type { MentionNodeAttrs } from "@tiptap/extension-mention";
import type { SuggestionKeyDownProps, SuggestionOptions, SuggestionProps } from "@tiptap/suggestion";
import { mount, unmount } from "svelte";
import { listUsers, type User } from "$lib/api";
import SuggestionPopup from "./UserSuggestionPopup.svelte";

type PopupExports = {
	onKeyDown: (props: SuggestionKeyDownProps) => boolean;
};

const SUGGESTION_LIMIT = 5;
const SEARCH_DEBOUNCE_MS = 150;

export const RezUserSuggestion: Partial<SuggestionOptions<User, MentionNodeAttrs>> = {
	allowSpaces: true,
	debounce: SEARCH_DEBOUNCE_MS,

	command: ({ editor, range, props }) => {
		const nodeAfter = editor.view.state.selection.$to.nodeAfter;
		const overrideSpace = nodeAfter?.text?.startsWith(" ");

		if (overrideSpace) {
			range.to += 1;
		}

		const content: Content[] = [
			{
				type: "rez-user-mention",
				attrs: props,
			},
			{
				type: "text",
				text: " ",
			},
		];

		editor.chain().focus().insertContentAt(range, content).run();
		window.getSelection()?.collapseToEnd();
	},

	items: async ({ query, signal }) => {
		const search = query.trim();
		const { data } = await listUsers({
			query: {
				page: 1,
				pageSize: SUGGESTION_LIMIT,
				search: search || undefined,
			},
			signal,
		});

		return data?.data ?? [];
	},

	// The popup mounts outside the editor. Inside the suggestion decoration, ProseMirror would read the
	// popup's DOM changes as document edits.
	render: () => {
		let popupProps = $state<SuggestionProps<User, MentionNodeAttrs>>();
		let popup: PopupExports | undefined;
		let unmountPopup: (() => void) | undefined;

		return {
			onStart: (props) => {
				popupProps = props;
				const target = document.createElement("div");
				target.className = "z-50";
				const instance = mount(SuggestionPopup, { target, props: popupProps });
				const unposition = props.mount(target);
				popup = instance;
				unmountPopup = () => {
					unmount(instance);
					unposition();
				};
			},

			onUpdate: (props) => {
				if (!popupProps) {
					return;
				}

				popupProps.items = props.items;
				popupProps.loading = props.loading;
				popupProps.command = props.command;
			},

			onKeyDown: (props) => {
				return popup?.onKeyDown(props) ?? false;
			},

			onExit: () => {
				unmountPopup?.();
				unmountPopup = undefined;
				popup = undefined;
				popupProps = undefined;
			},
		};
	},
};
