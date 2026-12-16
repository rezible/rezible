<script lang="ts">
	import type { EventProjection } from "$lib/api";
	import { formatTime } from "$lib/time";
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import ProjectedEntity from "./ProjectedEntity.svelte";

	type Props = {
		projection?: EventProjection;
	};
	const { projection }: Props = $props();
</script>

<div class="grid gap-3">
	<div class="text-sm font-medium">Projection</div>

	{#if projection}
		{@const attrs = projection.attributes}
		<div class="grid gap-3 rounded-md border bg-background p-3">
			<div class="text-xs text-muted-foreground">
				Completed {formatTime(attrs.completedAt)}
			</div>

			<div class="grid gap-2">
				<div class="text-xs font-medium text-muted-foreground">Projected entities</div>
				{#each attrs.entities as entity (`${projection.id}-${entity.entityKind}-${entity.entityId}`)}
					<ProjectedEntity {entity} />
				{:else}
					<EmptyState variant="line" message="No projected entities" />
				{/each}
			</div>
		</div>
	{:else}
		<EmptyState variant="line" message="No projection recorded for this event" />
	{/if}
</div>
