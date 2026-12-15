<script lang="ts" module>
	/** A boundary that renders this fallback catches the error, so it is logged here instead. */
	export const reportViewError = (error: unknown) => {
		console.error("view failed to render", error);
	};
</script>

<script lang="ts">
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";

	type Props = {
		/** Re-renders the failed content. */
		reset: () => void;
	};
	const { reset }: Props = $props();
</script>

<div class="mx-auto w-full max-w-[880px] p-4 sm:p-6">
	<Alert.Root variant="destructive">
		<Alert.Title class="text-sm font-semibold">This page failed to load</Alert.Title>
		<Alert.Description>Something went wrong while showing this page.</Alert.Description>
		<Alert.Action>
			<Button size="sm" variant="outline" onclick={reset}>Try again</Button>
		</Alert.Action>
	</Alert.Root>
</div>
