<script lang="ts">
	import * as Table from "$components/ui/table";
	import {
		bucketRangeText,
		bucketRatioText,
		bucketResultText,
		bucketZoneText,
		formatCount,
	} from "$features/system/lib/health/health";
	import type { EntityHealthRequestErrorRatioEvidence } from "$lib/api";
	import { formatTime } from "$lib/time";

	type Props = {
		evidence: EntityHealthRequestErrorRatioEvidence;
	};
	const { evidence }: Props = $props();

	const zone = $derived(bucketZoneText(evidence.older.start));
	const buckets = $derived([
		{ position: "Older", bucket: evidence.older },
		{ position: "Newer", bucket: evidence.newer },
	]);
</script>

<Table.Root class="text-xs">
	<Table.Header>
		<Table.Row>
			<Table.Head>Bucket ({zone})</Table.Head>
			<Table.Head>Result</Table.Head>
			<Table.Head class="text-right">Errors</Table.Head>
			<Table.Head class="text-right">Requests</Table.Head>
			<Table.Head class="text-right">Rate</Table.Head>
		</Table.Row>
	</Table.Header>
	<Table.Body>
		{#each buckets as { position, bucket } (position)}
			<Table.Row>
				<Table.Cell>
					<span class="text-muted-foreground">{position}</span>
					<time datetime={bucket.start} title={formatTime(bucket.start)} class="tabular-nums">
						{bucketRangeText(bucket.start, bucket.end)}
					</time>
				</Table.Cell>
				<Table.Cell class="whitespace-normal">{bucketResultText(bucket)}</Table.Cell>
				<Table.Cell class="text-right tabular-nums">{formatCount(bucket.errors)}</Table.Cell>
				<Table.Cell class="text-right tabular-nums">{formatCount(bucket.requests)}</Table.Cell>
				<Table.Cell class="text-right tabular-nums">{bucketRatioText(bucket)}</Table.Cell>
			</Table.Row>
		{/each}
	</Table.Body>
</Table.Root>
