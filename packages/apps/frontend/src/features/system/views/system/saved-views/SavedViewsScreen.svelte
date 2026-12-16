<script lang="ts">
	import EmptyState from "$components/common/empty-state/EmptyState.svelte";
	import PageCanvas from "$components/layout/page-canvas/PageCanvas.svelte";
</script>

<PageCanvas>
	<section aria-label="Saved views">
		<EmptyState variant="panel" message="Saved views are not available yet." />
	</section>
</PageCanvas>
