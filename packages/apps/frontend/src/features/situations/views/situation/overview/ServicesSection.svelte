<script lang="ts">
	import { resolve } from "$app/paths";
	import SectionHeading from "$components/common/section-heading/SectionHeading.svelte";
	import type { BriefServiceView } from "$features/situations/lib/brief";
	import BriefServiceName from "./BriefServiceName.svelte";

	type Props = { services: BriefServiceView[] };
	const { services }: Props = $props();
</script>

<section aria-labelledby="services-title" class="flex flex-col gap-3">
	<SectionHeading id="services-title" title="Services" />
	<ul class="flex flex-col gap-1">
		{#each services as service (service.id)}
			<li>
				<BriefServiceName {service} href={resolve("/system/services/[id]", { id: service.id })} />
			</li>
		{/each}
	</ul>
</section>
