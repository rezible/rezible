<script lang="ts">
	import type { Snippet } from "svelte";
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";
	import RiCloseLine from "remixicon-svelte/icons/close-line";
	import RiRefreshLine from "remixicon-svelte/icons/refresh-line";
	import { errorDisplay, type ApiError } from "$lib/api";

	type Props = {
		error: ApiError | undefined;
		onDismiss?: () => void;
		onRetry?: () => void;
		retryLabel?: string;
		actions?: Snippet;
		dismissable?: boolean;
	};
	let {
		error = $bindable(),
		onDismiss,
		onRetry,
		retryLabel = "Retry",
		actions,
		dismissable = true,
	}: Props = $props();

	const display = $derived(error ? errorDisplay(error) : undefined);
</script>

{#if !!display}
	<Alert.Root variant="destructive">
		<Alert.Title class="font-semibold text-sm">{display.title}</Alert.Title>
		{#if display.detail}
			<Alert.Description>{display.detail}</Alert.Description>
		{/if}

		{#if onRetry || actions}
			<div class="mt-2 flex flex-wrap items-center gap-2 text-foreground">
				{#if onRetry}
					<Button variant="outline" size="sm" onclick={onRetry}>
						<RiRefreshLine aria-hidden="true" />
						{retryLabel}
					</Button>
				{/if}
				{@render actions?.()}
			</div>
		{/if}

		{#if onDismiss}
			<Alert.Action>
				<Button size="icon-sm" variant="ghost" aria-label="Dismiss error" onclick={onDismiss}>
					<RiCloseLine />
				</Button>
			</Alert.Action>
		{/if}

		{#if dismissable}
			<Alert.Action>
				<Button
					aria-label="Dismiss error"
					size="icon-sm"
					variant="ghost"
					onclick={() => {
						error = undefined;
					}}
				>
					<RiCloseLine />
				</Button>
			</Alert.Action>
		{/if}
	</Alert.Root>
{/if}
