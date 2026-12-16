<script lang="ts">
	import * as Alert from "$components/ui/alert";
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import Panel from "$components/common/panel/Panel.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { cn } from "$lib/utils";
	import { statusToneTextClass } from "$components/common/status-badge/status";
	import { useInvestigationRunController } from "./investigation-run.svelte";

	/** Without its headline, it shows only pending evidence changes and "Update now", when there are any. */
	type Props = { class?: string; headline?: boolean };
	const { class: className, headline = true }: Props = $props();

	const run = useInvestigationRunController();

	const notice = $derived(run.updateNotice);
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
				!!run.updateError)
	);
</script>

{#if notice && visible}
	<Panel role="status" class={cn("flex items-start gap-3", className)}>
		<!-- The icon matches the 20px line height of the first line, so it centres on the headline. -->
		{#if headline}
			<notice.status.icon
				class={cn("size-5 shrink-0", statusToneTextClass[notice.status.tone])}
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
			{#if run.updateError}
				<Alert.Root variant="destructive">
					<Alert.Title>Update could not start</Alert.Title>
					<Alert.Description>{run.updateError}</Alert.Description>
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
						disabled={run.updateMutation.isPending || !!notice.budgetMessage}
						onclick={run.updateNow}
					>
						{#if run.updateMutation.isPending}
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
