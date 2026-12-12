<script lang="ts">
	import type { PageProps } from "./$types";
	import LearningView from "$features/learnings/views/learning";

	const { params }: PageProps = $props();
</script>

<LearningView id={params.id} />
