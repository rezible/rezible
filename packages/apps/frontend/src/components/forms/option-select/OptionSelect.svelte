<script lang="ts" module>
	export type SelectOption<V extends string = string> = {
		value: V;
		label: string;
		disabled?: boolean;
	};
</script>

<script lang="ts" generics="T extends string">
	import type { Snippet } from "svelte";
	import * as Select from "$components/ui/select";
	import { cn } from "$lib/utils";

	type Props = {
		options: readonly SelectOption<T>[];
		value?: T;
		onchange?: (value: T) => void;
		id?: string;
		/** Renders a visible label above the trigger and sets the trigger's accessible name to "{label}: {chosen}". */
		label?: string;
		/** Shown in muted text when `value` matches no option. */
		placeholder?: string;
		size?: "sm" | "default";
		disabled?: boolean;
		class?: string;
		triggerClass?: string;
		contentClass?: string;
		align?: "start" | "center" | "end";
		/** Optional custom option content rendered inside each `Select.Item`. Trigger always shows plain text. */
		item?: Snippet<[SelectOption<T>]>;
		"aria-label"?: string;
		"aria-invalid"?: boolean | "true" | "false";
		"aria-describedby"?: string;
	};

	const generatedId = $props.id();
	let {
		options,
		value = $bindable(),
		onchange,
		id = `${generatedId}-select`,
		label,
		placeholder,
		size = "default",
		disabled = false,
		class: className,
		triggerClass,
		contentClass,
		align = "start",
		item,
		"aria-label": ariaLabel,
		"aria-invalid": ariaInvalid,
		"aria-describedby": ariaDescribedBy,
	}: Props = $props();

	const selectedValue = $derived(value ?? "");
	const selectedOption = $derived(options.find((option) => option.value === selectedValue));
	const displayText = $derived(selectedOption?.label ?? placeholder ?? "");
	const isPlaceholder = $derived(!selectedOption);

	const resolvedAriaLabel = $derived(ariaLabel ?? (label ? `${label}: ${displayText}` : undefined));

	const handleValueChange = (next: string) => {
		const matched = options.find((option) => option.value === next);
		if (!matched || matched.disabled) {
			return;
		}
		value = matched.value;
		onchange?.(matched.value);
	};
</script>

{#snippet selectControl(extraTriggerClass?: string)}
	<Select.Root
		type="single"
		value={selectedValue}
		onValueChange={handleValueChange}
		allowDeselect={false}
		{disabled}
	>
		<Select.Trigger
			{id}
			{size}
			aria-label={resolvedAriaLabel}
			aria-invalid={ariaInvalid}
			aria-describedby={ariaDescribedBy}
			class={cn(
				"w-full",
				!isPlaceholder ? "data-placeholder:text-foreground" : "text-muted-foreground",
				extraTriggerClass,
				triggerClass
			)}
		>
			<span class="truncate">{displayText}</span>
		</Select.Trigger>
		<Select.Content {align} class={contentClass}>
			{#each options as option (option.value)}
				<Select.Item value={option.value} label={option.label} disabled={option.disabled}>
					{#if item}
						{@render item(option)}
					{:else}
						<span class="truncate">{option.label}</span>
					{/if}
				</Select.Item>
			{/each}
		</Select.Content>
	</Select.Root>
{/snippet}

{#if label}
	<div class={cn("flex min-w-0 flex-col gap-1.5", className)}>
		<label for={id} class="text-sm font-medium text-foreground">{label}</label>
		{@render selectControl()}
	</div>
{:else}
	{@render selectControl(className)}
{/if}
