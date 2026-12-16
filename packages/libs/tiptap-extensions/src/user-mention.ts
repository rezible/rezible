import Mention from "@tiptap/extension-mention";

export type SuggestionExtensionType = typeof Mention.options.suggestion;

// Mentions render as plain text spans while user profiles are hidden. Mention's default rendering stores
// the user ID and display name in data attributes, which its HTML parser reads back.
export const RezUserMentionExtension = Mention.extend({
    name: "rez-user-mention",
}).configure({
    deleteTriggerWithBackspace: true,
    HTMLAttributes: {
        class: 'rez-user-mention',
    },
})
