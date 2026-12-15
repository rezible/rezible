<script lang="ts">
	import * as NativeSelect from "$components/ui/native-select";
	import type { DetailMode } from "$features/system/lib/system-map/detail";
	import type { RelationshipMode } from "$features/system/lib/system-map/rollup";

	type Props = {
		detailMode: DetailMode;
		relationshipMode: RelationshipMode;
	};

	let { detailMode = $bindable(), relationshipMode = $bindable() }: Props = $props();

	const detailId = $props.id();
	const relationshipsId = `${detailId}-relationships`;
</script>

<div class="flex items-center gap-2 text-sm">
	<label for={detailId}>Detail</label>
	<NativeSelect.Root id={detailId} size="sm" bind:value={detailMode}>
		<NativeSelect.Option value="auto">Auto</NativeSelect.Option>
		<NativeSelect.Option value="landscape">Landscape</NativeSelect.Option>
		<NativeSelect.Option value="runtime">Runtime</NativeSelect.Option>
	</NativeSelect.Root>
</div>
<div class="flex items-center gap-2 text-sm">
	<label for={relationshipsId}>Relationships</label>
	<NativeSelect.Root id={relationshipsId} size="sm" bind:value={relationshipMode}>
		<NativeSelect.Option value="focused">Focused</NativeSelect.Option>
		<NativeSelect.Option value="all">All</NativeSelect.Option>
	</NativeSelect.Root>
</div>
