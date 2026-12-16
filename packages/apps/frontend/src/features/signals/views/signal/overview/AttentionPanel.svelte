<script lang="ts">
	import * as Field from "$components/ui/field";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import * as RadioGroup from "$components/ui/radio-group";
	import { Spinner } from "$components/ui/spinner";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import { attentionLevelOptions } from "$features/signals/lib/attention";
	import { useAlertViewController } from "../controller.svelte";

	const view = useAlertViewController();
	const pending = $derived(view.attentionMutation.isPending);
	const setAt = $derived(view.attention?.setAt);
</script>

{#snippet saving()}
	{#if pending}
		<Spinner aria-label="Saving" />
	{/if}
{/snippet}

<ContextGroup title="Attention" actions={saving}>
	<Field.Set>
		<Field.Legend class="sr-only">How this definition's alerts may raise situations</Field.Legend>
		<RadioGroup.Root
			value={view.attentionLevel}
			onValueChange={view.setAttentionLevel}
			disabled={pending}
		>
			{#each attentionLevelOptions as option (option.value)}
				<Field.Field orientation="horizontal">
					<RadioGroup.Item value={option.value} id={`attention-${option.value}`} />
					<Field.Content>
						<Field.Label for={`attention-${option.value}`}>{option.label}</Field.Label>
						<Field.Description>{option.help}</Field.Description>
					</Field.Content>
				</Field.Field>
			{/each}
		</RadioGroup.Root>
	</Field.Set>

	<p class="text-xs text-muted-foreground">
		{#if setAt}
			Changed <Timestamp value={setAt} />.
		{:else}
			Applies immediately.
		{/if}
		Rezible reassesses affected situations after a change.
	</p>
</ContextGroup>
