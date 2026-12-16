<script lang="ts">
	import * as Tabs from "$components/ui/tabs";
	import ListTemplateSpecimen from "./ListTemplateSpecimen.svelte";
	import DetailTemplateSpecimen from "./DetailTemplateSpecimen.svelte";
	import FormTemplateSpecimen from "./FormTemplateSpecimen.svelte";
	import StatesTemplateSpecimen from "./StatesTemplateSpecimen.svelte";

	let activeTemplate = $state("list");
</script>

<Tabs.Root bind:value={activeTemplate} class="flex flex-col gap-6">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<Tabs.List aria-label="Page templates">
			<Tabs.Trigger id="template-tab-list" value="list">List</Tabs.Trigger>
			<Tabs.Trigger id="template-tab-detail" value="detail">Detail</Tabs.Trigger>
			<Tabs.Trigger id="template-tab-form" value="form">Form</Tabs.Trigger>
			<Tabs.Trigger id="template-tab-states" value="states">States</Tabs.Trigger>
		</Tabs.List>
	</div>

	<Tabs.Content value="list">
		<ListTemplateSpecimen />
	</Tabs.Content>

	<Tabs.Content value="detail">
		<DetailTemplateSpecimen />
	</Tabs.Content>

	<Tabs.Content value="form">
		<FormTemplateSpecimen />
	</Tabs.Content>

	<Tabs.Content value="states">
		<StatesTemplateSpecimen />
	</Tabs.Content>
</Tabs.Root>
