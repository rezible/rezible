<script lang="ts">
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import Panel from "$components/common/panel/Panel.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { cn } from "$lib/utils";
	import { statusToneTextClass } from "$components/common/status-badge/status";
	import { useSituationController } from "./controller.svelte";

	/** Without its headline, it shows only pending evidence changes and "Update now", when there are any. */
	type Props = { class?: string; headline?: boolean };
	const { class: className, headline = true }: Props = $props();

	const controller = useSituationController();

	const notice = $derived(controller.updateNotice);
	/** Pending evidence changes, unless the shown headline already states them. */
	const pendingLine = $derived.by(() => {
		if (headline && notice?.message === notice?.pendingMessage) {
			return undefined;
		}
		return notice?.pendingMessage;
	});
	const visible = $derived(
		!!notice &&
			(headline ||
				!!pendingLine ||
				notice.offerUpdate ||
				!!notice.prunedMessage ||
				!!notice.budgetMessage ||
				!!controller.updateError)
	);
</script>

{#if notice && visible}
	<Panel role="status" class={cn("flex items-start gap-3", className)}>
		{#if headline}
			<notice.status.icon
				class={cn("mt-0.5 size-5 shrink-0", statusToneTextClass[notice.status.tone])}
				aria-hidden="true"
			/>
		{/if}
		<div class="flex min-w-0 flex-1 flex-col gap-3 text-sm">
			{#if headline}
				<p>
					{notice.message}
					{#if notice.at}
						<Timestamp value={notice.at} style="short" />{notice.messageEnd}
					{/if}
				</p>
			{/if}
			{#if pendingLine}
				<p class="text-muted-foreground">{pendingLine}</p>
			{/if}
			{#if controller.updateError}
				<Alert.Root variant="destructive">
					<Alert.Title>Update could not start</Alert.Title>
					<Alert.Description>{controller.updateError}</Alert.Description>
				</Alert.Root>
			{/if}
			{#if notice.prunedMessage}
				<p class="text-muted-foreground">{notice.prunedMessage}</p>
			{/if}
			{#if notice.budgetMessage}
				<p class="text-muted-foreground">{notice.budgetMessage}</p>
			{/if}
			{#if notice.offerUpdate}
				<div>
					<Button
						variant="outline"
						size="sm"
						disabled={controller.updateMutation.isPending || !!notice.budgetMessage}
						onclick={controller.updateNow}
					>
						{#if controller.updateMutation.isPending}
							<Spinner data-icon="inline-start" />
							Updating
						{:else}
							Update now
						{/if}
					</Button>
				</div>
			{/if}
		</div>
	</Panel>
{/if}
