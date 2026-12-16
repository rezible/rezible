<script lang="ts">
	import type { Component } from "svelte";
	import RiBold from "remixicon-svelte/icons/bold";
	import RiItalic from "remixicon-svelte/icons/italic";
	import RiCodeLine from "remixicon-svelte/icons/code-line";
	import { Button } from "$components/ui/button";
	import { activeEditor, activeStatus } from "../activeEditor.svelte";

	const runCmd = $derived(activeEditor.tryRunCommand);
</script>

{#snippet markButton(label: string, active: boolean, Icon: Component, cmd: VoidFunction)}
	<Button
		variant={active ? "secondary" : "ghost"}
		size="icon-sm"
		aria-label={label}
		aria-pressed={active}
		title={label}
		onclick={() => cmd()}
	>
		<Icon aria-hidden="true" />
	</Button>
{/snippet}

<div class="flex items-center w-full h-8">
	<div class="flex items-center gap-1 px-2">
		{@render markButton(
			"Bold",
			activeStatus.bold,
			RiBold,
			runCmd((cmd) => cmd.toggleMark("bold"))
		)}
		{@render markButton(
			"Italic",
			activeStatus.italic,
			RiItalic,
			runCmd((cmd) => cmd.toggleMark("italic"))
		)}
		{@render markButton(
			"Code",
			activeStatus.code,
			RiCodeLine,
			runCmd((cmd) => cmd.toggleMark("code"))
		)}
	</div>
</div>
