<script lang="ts">
	import type { PageProps } from "./$types";
	import EntityView from "$features/system/views/entity";

	const { params }: PageProps = $props();
</script>

{#key params.id}
	<EntityView id={params.id} />
{/key}
