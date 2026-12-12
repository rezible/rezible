<script lang="ts">
	import { onMount } from "svelte";
	import type { HocuspocusProvider } from "@hocuspocus/provider";
	import {
		configureBaseExtensions,
		configureUserMentionExtension,
		configureAnnotationExtension,
		configureDraftDiscussionHighlightExtension,
	} from "@rezible/tiptap-extensions";
	import Collaboration from "@tiptap/extension-collaboration";
	import CollaborationCaret from "@tiptap/extension-collaboration-caret";
	import { Placeholder } from "@tiptap/extensions";

	import type { RetrospectiveReportSection } from "$lib/api";
	import { useUserSessionState } from "$lib/user-session.svelte";
	import TiptapEditor, { Editor as SvelteEditor } from "$components/tiptap-editor/TiptapEditor.svelte";
	import { RezUserSuggestion } from "$components/tiptap-editor/user-suggestions/user-suggestion.svelte";
	import { activeAnnotation, activeEditor } from "../activeEditor.svelte";
	import { useIncidentView } from "../../controller.svelte";
	import { useIncidentCollaboration } from "../../collaboration.svelte";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import {
		emptyReadOnlySectionText,
		reportSectionPrompt,
		useIncidentReportController,
	} from "../controller.svelte";
	import MenuBar from "./MenuBar.svelte";
	import { watch } from "runed";

	type Props = {
		section: RetrospectiveReportSection;
		focusEditor: () => void;
	};
	let { section, focusEditor = $bindable() }: Props = $props();

	const session = useUserSessionState();
	const collab = useIncidentCollaboration();

	const view = useIncidentView();
	const report = useIncidentReportController();
	const isEditable = $derived(!!view.documentAccess?.canEdit && collab.canEdit && collab.initialSynced);

	// TODO: load this
	const userAccentColor = "#a33333";

	const configureEditorExtensions = (field: string, provider: HocuspocusProvider) => {
		const user = { name: session.user?.attributes.name, color: userAccentColor };
		return [
			...configureBaseExtensions(false),
			configureUserMentionExtension(RezUserSuggestion),
			configureAnnotationExtension(activeAnnotation.set),
			configureDraftDiscussionHighlightExtension(session.user?.id),
			Collaboration.configure({ document: provider.document, field }),
			CollaborationCaret.configure({ provider, user }),
			Placeholder.configure({
				showOnlyWhenEditable: false,
				placeholder: ({ editor }) => {
					if (editor.isEditable) {
						return reportSectionPrompt(section);
					}
					return emptyReadOnlySectionText;
				},
			}),
		];
	};

	let editor = $state<SvelteEditor>();
	const createEditor = (provider?: HocuspocusProvider) => {
		if (editor) {
			if (activeEditor.editor === editor) activeEditor.clear();
			report.registerEditor(section.field);
			editor.destroy();
			editor = undefined;
		}
		if (!provider) return;
		editor = new SvelteEditor({
			extensions: configureEditorExtensions(section.field, provider),
			editable: isEditable,
			autofocus: false,
			editorProps: {
				attributes: {
					class: "max-w-none focus:outline-none min-h-20",
				},
			},
			onFocus({ editor }) {
				activeEditor.set(editor, section.field);
			},
		});
		report.registerEditor(section.field, editor);
	};
	watch(() => collab.provider, createEditor);
	watch(
		() => isEditable,
		(editable) => {
			editor?.setEditable(editable);
		}
	);
	onMount(() => {
		return () => {
			if (!editor) return;
			report.registerEditor(section.field);
			if (activeEditor.editor === editor) activeEditor.clear();
			if (!editor.isDestroyed) editor.destroy();
		};
	});

	const onEditorContainerFocused = () => {
		if (!editor || editor.isFocused) return;
		editor.chain().focus("end").run();
	};
	focusEditor = onEditorContainerFocused;
</script>

<SectionHeading id="{section.field}-title" title={section.title}>
	{#snippet actions()}
		{#if isEditable && activeEditor.field === section.field}
			<MenuBar />
		{/if}
	{/snippet}
</SectionHeading>

<div
	class="border-t border-border py-4 first:border-t-0"
	tabindex="-1"
	spellcheck="false"
	onfocus={onEditorContainerFocused}
>
	{#if editor}
		{#key editor}
			<TiptapEditor bind:editor />
		{/key}
	{/if}
</div>
