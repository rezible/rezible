<script lang="ts">
	import type { PageProps } from "./$types";
	import ServiceView from "$features/services/views/service";

	const { params }: PageProps = $props();
</script>

<ServiceView id={params.id} />
