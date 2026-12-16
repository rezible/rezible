<script lang="ts">
	import RiAddLine from "remixicon-svelte/icons/add-line";
	import RiCloseLine from "remixicon-svelte/icons/close-line";

	import { Button } from "$components/ui/button";
	import { Input } from "$components/ui/input";
	import * as NativeSelect from "$components/ui/native-select";
	import { emptyMatcher, type MatcherDraft } from "$features/system/lib/watches/watches";

	type Props = {
		matchers: MatcherDraft[];
		label: string;
		idPrefix: string;
		max: number;
	};
	let { matchers = $bindable(), label, idPrefix, max }: Props = $props();

	const canAdd = $derived(matchers.length < max);
	const canRemove = $derived(matchers.length > 1);

	function add() {
		matchers.push(emptyMatcher());
	}

	function remove(index: number) {
		matchers.splice(index, 1);
	}
</script>

<fieldset class="flex flex-col gap-2">
	<legend class="text-sm font-medium">{label}</legend>
	{#each matchers as matcher, index (index)}
		<div class="flex flex-wrap items-center gap-2">
			<Input
				id={`${idPrefix}-label-${index}`}
				class="w-40 font-mono"
				placeholder="label"
				aria-label={`${label} ${index + 1} label`}
				bind:value={matcher.label}
			/>
			<NativeSelect.Root
				class="w-24"
				aria-label={`${label} ${index + 1} operator`}
				bind:value={matcher.op}
			>
				<NativeSelect.Option value="eq">=</NativeSelect.Option>
				<NativeSelect.Option value="regex">=~</NativeSelect.Option>
			</NativeSelect.Root>
			<Input
				class="w-56 font-mono"
				placeholder="value"
				aria-label={`${label} ${index + 1} value`}
				bind:value={matcher.value}
			/>
			{#if canRemove}
				<Button
					variant="ghost"
					size="icon-sm"
					aria-label={`Remove ${label} ${index + 1}`}
					onclick={() => remove(index)}
				>
					<RiCloseLine />
				</Button>
			{/if}
		</div>
	{/each}
	{#if canAdd}
		<div>
			<Button variant="outline" size="sm" onclick={add}>
				<RiAddLine data-icon="inline-start" />
				Add matcher
			</Button>
		</div>
	{/if}
</fieldset>
