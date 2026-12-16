<script lang="ts">
	import { Checkbox } from "$components/ui/checkbox";
	import * as Field from "$components/ui/field";
	import * as Table from "$components/ui/table";
	import {
		previewFailureText,
		previewVolumeText,
		previewWarningText,
		sampleLabels,
		selectorText,
	} from "$features/system/lib/health/health";
	import type { EntityHealthBindingPreview } from "$lib/api";

	type Props = {
		preview: EntityHealthBindingPreview;
		confirmed: boolean;
		// What the manager confirms the selectors isolate.
		scopeText: string;
		idPrefix: string;
		onConfirmedChange: (confirmed: boolean) => void;
	};
	const { preview, confirmed, scopeText, idPrefix, onConfirmedChange }: Props = $props();

	const verification = $derived(preview.verification);
	const selectors = $derived(selectorText(preview.read));
	const labels = $derived(sampleLabels(preview.seriesSample));
</script>

<section class="flex flex-col gap-3 rounded-md border bg-card p-3 text-xs" aria-label="Read preview">
	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
		<dt class="text-muted-foreground">Datasource</dt>
		<dd class="font-mono wrap-anywhere">{preview.datasource}</dd>
		<dt class="text-muted-foreground">Requests</dt>
		<dd class="font-mono wrap-anywhere">{selectors.requests}</dd>
		<dt class="text-muted-foreground">Errors</dt>
		<dd class="font-mono wrap-anywhere">{selectors.errors}</dd>
		{#if verification.verified}
			<dt class="text-muted-foreground">Last hour</dt>
			<dd class="tabular-nums">{previewVolumeText(verification)}</dd>
		{/if}
	</dl>

	{#if !verification.verified}
		<p class="text-status-danger-foreground">{previewFailureText(verification)}</p>
	{/if}

	{#each preview.warnings as warning (warning)}
		<p class="text-status-warning-foreground">{previewWarningText(warning)}</p>
	{/each}

	{#if preview.seriesSample.length > 0}
		<div class="flex flex-col gap-1">
			<span class="font-medium">Sample of matched series</span>
			<Table.Root>
				<Table.Header>
					<Table.Row>
						{#each labels as label (label)}
							<Table.Head class="font-mono">{label}</Table.Head>
						{/each}
					</Table.Row>
				</Table.Header>
				<Table.Body>
					{#each preview.seriesSample as series, index (index)}
						<Table.Row>
							{#each labels as label (label)}
								<Table.Cell class="font-mono">{series[label] ?? "—"}</Table.Cell>
							{/each}
						</Table.Row>
					{/each}
				</Table.Body>
			</Table.Root>
			<p class="text-muted-foreground">
				At most five series, with only the labels the selectors name. A preview cannot show that the
				selectors exclude series it did not see.
			</p>
		</div>
	{/if}

	{#if verification.verified}
		<Field.Field orientation="horizontal">
			<Checkbox
				id={`${idPrefix}-confirm`}
				checked={confirmed}
				onCheckedChange={(checked) => onConfirmedChange(checked === true)}
			/>
			<Field.Label for={`${idPrefix}-confirm`} class="font-normal">
				These selectors isolate {scopeText}.
			</Field.Label>
		</Field.Field>
	{/if}
</section>
