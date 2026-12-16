<script lang="ts">
	import RiCloseLine from "remixicon-svelte/icons/close-line";
	import RiSearchLine from "remixicon-svelte/icons/search-line";
	import { Button } from "$components/ui/button";
	import { Input } from "$components/ui/input";

	type Props = {
		value: string;
		/** Called with the raw text on every keystroke; callers debounce and trim. */
		oninput: (value: string) => void;
		label?: string;
		placeholder?: string;
		/** Input element id, for pages and journeys that address the field directly. */
		id?: string;
	};

	const generatedId = $props.id();

	const {
		value,
		oninput,
		label = "Search",
		placeholder = "Search…",
		id = `${generatedId}-search`,
	}: Props = $props();

	let input = $state<HTMLInputElement | null>(null);

	const clear = () => {
		oninput("");
		input?.focus();
	};
</script>

<div class="flex min-w-0 flex-col gap-1.5">
	<label for={id} class="text-sm font-medium text-foreground">{label}</label>
	<div class="relative">
		<RiSearchLine
			class="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground"
			aria-hidden="true"
		/>
		<Input
			bind:ref={input}
			{id}
			type="search"
			{placeholder}
			class="pr-9 pl-9"
			{value}
			oninput={(event) => oninput(event.currentTarget.value)}
		/>
		{#if value !== ""}
			<Button
				variant="ghost"
				size="icon-xs"
				class="absolute top-1/2 right-0.5 size-7 -translate-y-1/2 text-muted-foreground"
				aria-label="Clear search"
				onclick={clear}
			>
				<RiCloseLine aria-hidden="true" />
			</Button>
		{/if}
	</div>
</div>
