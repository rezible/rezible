<script lang="ts">
	import type { MentionNodeAttrs } from "@tiptap/extension-mention";
	import type { SuggestionKeyDownProps, SuggestionProps } from "@tiptap/suggestion";
	import type { User } from "$lib/api";
	import { cn } from "$lib/utils";

	type Props = SuggestionProps<User, MentionNodeAttrs>;

	const { items, command, loading }: Props = $props();

	let highlighted = $state(0);
	$effect(() => {
		if (items.length) highlighted = 0;
	});

	const acceptUser = (idx: number) => {
		const user = items[idx];
		command({ id: user.id, label: user.attributes.name });
	};

	const handleUp = () => {
		if (items.length === 0) {
			return true;
		}

		highlighted = (highlighted + items.length - 1) % items.length;
		return true;
	};
	const handleDown = () => {
		if (items.length === 0) {
			return true;
		}

		highlighted = (highlighted + 1) % items.length;
		return true;
	};
	const handleEnter = () => {
		if (items.length == 0) return true;
		if (highlighted >= 0 && highlighted < items.length) {
			acceptUser(highlighted);
		}
		return true;
	};

	export const onKeyDown = (props: SuggestionKeyDownProps): boolean => {
		switch (props.event.key) {
			case "ArrowUp":
				return handleUp();
			case "ArrowDown":
				return handleDown();
			case "Enter":
				return handleEnter();
			default:
				return false;
		}
	};
</script>

<div class="flex flex-col gap-1 rounded-md border bg-card py-1 shadow-md">
	{#if items.length === 0 && loading}
		<div class="mx-2 text-muted-foreground">Searching…</div>
	{:else if items.length === 0}
		<div class="mx-2">No matching users</div>
	{:else}
		{#each items as user, i (user.id)}
			<button
				onclick={() => acceptUser(i)}
				class={cn(
					"flex flex-col items-start px-2 text-left",
					highlighted === i ? "bg-primary text-primary-foreground" : ""
				)}
			>
				<span>{user.attributes.name}</span>
				<span class="text-xs opacity-70">{user.attributes.email}</span>
			</button>
		{/each}
	{/if}
</div>
