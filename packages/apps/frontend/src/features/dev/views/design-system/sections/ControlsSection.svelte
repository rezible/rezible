<script lang="ts">
	import RiCheckLine from "remixicon-svelte/icons/check-line";
	import RiLoader4Line from "remixicon-svelte/icons/loader-4-line";
	import FilterMultiSelect from "$components/forms/filter-multi-select/FilterMultiSelect.svelte";
	import OptionSelect, { type SelectOption } from "$components/forms/option-select/OptionSelect.svelte";
	import * as Card from "$components/ui/card";
	import { Button } from "$components/ui/button";
	import { Checkbox } from "$components/ui/checkbox";
	import * as Field from "$components/ui/field";
	import { Input } from "$components/ui/input";
	import { NativeSelect, NativeSelectOption } from "$components/ui/native-select";
	import * as RadioGroup from "$components/ui/radio-group";
	import { Switch } from "$components/ui/switch";
	import * as Tabs from "$components/ui/tabs";
	import { Textarea } from "$components/ui/textarea";
	import { Toggle } from "$components/ui/toggle";
	import { cn } from "$lib/utils";

	let checked = $state(true);
	let switched = $state(true);

	const filterStatusOptions: readonly SelectOption<string>[] = [
		{ value: "", label: "All statuses" },
		{ value: "raised", label: "Raised" },
		{ value: "watching", label: "Watching" },
		{ value: "resolved", label: "Resolved" },
		{ value: "archived", label: "Archived (read-only)", disabled: true },
	];
	let filterStatus = $state("");

	const severityOptions = [
		{ value: "sev1", label: "SEV-1 · Critical", color: "#a53724" },
		{ value: "sev2", label: "SEV-2 · High", color: "#80520a" },
		{ value: "sev3", label: "SEV-3 · Moderate", color: "#315d70" },
		{ value: "sev4", label: "SEV-4 · Low", color: "#626a70", disabled: true },
	] as const;
	let selectedSeverity = $state("");

	let nativeEnv = $state("");

	const kindOptions: readonly SelectOption<string>[] = [
		{ value: "deployment", label: "Deployment" },
		{ value: "alert", label: "Alert" },
		{ value: "config", label: "Configuration" },
	];
	let selectedKinds = $state<string[]>(["deployment"]);
</script>

<section class="flex flex-col gap-6">
	<div class="grid gap-4 lg:grid-cols-2">
		<Card.Root>
			<Card.Header><Card.Title>Actions and states</Card.Title></Card.Header>
			<Card.Content class="flex flex-wrap gap-2">
				<Button><RiCheckLine data-icon="inline-start" />Open report</Button>
				<Button variant="outline">View evidence</Button>
				<Button variant="secondary">Secondary</Button>
				<Button variant="ghost">More</Button>
				<Button variant="destructive">Delete</Button>
				<Button disabled>Disabled</Button>
				<Button disabled class="min-w-28">
					<RiLoader4Line class="animate-spin motion-reduce:animate-none" data-icon="inline-start" />
					Loading
				</Button>
				<Button aria-invalid="true" variant="outline">Invalid</Button>
			</Card.Content>
		</Card.Root>

		<Card.Root>
			<Card.Header><Card.Title>Selection controls</Card.Title></Card.Header>
			<Card.Content class="flex flex-col gap-4">
				<div class="flex flex-wrap items-center gap-4">
					<label class="flex items-center gap-2"><Checkbox bind:checked />Checkbox</label>
					<RadioGroup.Root value="evidence" class="flex gap-3">
						<label class="flex items-center gap-2">
							<RadioGroup.Item value="evidence" />Evidence
						</label>
						<label class="flex items-center gap-2">
							<RadioGroup.Item value="timeline" />Timeline
						</label>
					</RadioGroup.Root>
					<label class="flex items-center gap-2"><Switch bind:checked={switched} />Switch</label>
					<Toggle pressed>Toggle</Toggle>
				</div>
				<Tabs.Root value="graph">
					<Tabs.List>
						<Tabs.Trigger value="graph">Filled tab</Tabs.Trigger>
						<Tabs.Trigger value="list">List</Tabs.Trigger>
					</Tabs.List>
				</Tabs.Root>
				<Tabs.Root value="findings">
					<Tabs.List variant="line">
						<Tabs.Trigger value="findings">Line tab</Tabs.Trigger>
						<Tabs.Trigger value="sources">Sources</Tabs.Trigger>
					</Tabs.List>
				</Tabs.Root>
			</Card.Content>
		</Card.Root>
	</div>

	<div class="grid gap-4 lg:grid-cols-2">
		<Card.Root>
			<Card.Header>
				<Card.Title>Fields</Card.Title>
				<Card.Description>Persistent labels, help, errors, and disabled values.</Card.Description>
			</Card.Header>
			<Card.Content>
				<Field.FieldGroup>
					<Field.Field>
						<Field.FieldLabel for="title">Investigation title</Field.FieldLabel>
						<Input id="title" value="Redis pressure and search timeouts" />
						<Field.FieldDescription>Use a concise human-readable summary.</Field.FieldDescription>
					</Field.Field>
					<Field.Field data-invalid>
						<Field.FieldLabel for="owner">Owner</Field.FieldLabel>
						<Input id="owner" aria-invalid="true" placeholder="Select an owner" />
						<Field.FieldError>Owner is required.</Field.FieldError>
					</Field.Field>
					<Field.Field>
						<Field.FieldLabel for="notes">Notes</Field.FieldLabel>
						<Textarea id="notes" value="Capture evidence and uncertainty here." />
					</Field.Field>
					<Field.Field data-disabled>
						<Field.FieldLabel for="source">Immutable source</Field.FieldLabel>
						<Input id="source" disabled value="Telemetry import" />
					</Field.Field>
				</Field.FieldGroup>
			</Card.Content>
		</Card.Root>

		<Card.Root>
			<Card.Header>
				<Card.Title>Choices and filters</Card.Title>
				<Card.Description>
					Custom single choice (meaningful empty and placeholder), native select, and multi-select
					filter.
				</Card.Description>
			</Card.Header>
			<Card.Content class="flex flex-col gap-4">
				<OptionSelect
					id="controls-option-status"
					label="Status (meaningful empty option)"
					options={filterStatusOptions}
					bind:value={filterStatus}
				/>

				<Field.Field>
					<Field.FieldLabel for="controls-option-severity">
						Severity (placeholder & swatches)
					</Field.FieldLabel>
					<OptionSelect
						id="controls-option-severity"
						options={severityOptions}
						placeholder="Choose severity…"
						bind:value={selectedSeverity}
					>
						{#snippet item(option)}
							{@const match = severityOptions.find((o) => o.value === option.value)}
							<span class="flex items-center gap-2">
								{#if match}
									<span
										class="size-2.5 shrink-0 rounded-full"
										style={`background-color: ${match.color}`}
										aria-hidden="true"
									></span>
								{/if}
								<span>{option.label}</span>
							</span>
						{/snippet}
					</OptionSelect>
				</Field.Field>

				<Field.Field>
					<Field.FieldLabel for="controls-native-env">Environment (native select)</Field.FieldLabel>
					<NativeSelect
						id="controls-native-env"
						class={cn("w-full", nativeEnv === "" && "[&_select]:text-muted-foreground")}
						bind:value={nativeEnv}
					>
						<NativeSelectOption value="">Choose an environment…</NativeSelectOption>
						<NativeSelectOption value="prod-eu" class="text-foreground">
							production-eu-west-1
						</NativeSelectOption>
						<NativeSelectOption value="prod-us" class="text-foreground">
							production-us-east-1
						</NativeSelectOption>
						<NativeSelectOption value="legacy" disabled>
							legacy-eu-central (read-only)
						</NativeSelectOption>
					</NativeSelect>
				</Field.Field>

				<FilterMultiSelect
					id="controls-multi-kind"
					label="Event kind (multiple filter)"
					noun="kinds"
					options={kindOptions}
					value={selectedKinds}
					onchange={(next) => {
						selectedKinds = next;
					}}
				/>
			</Card.Content>
		</Card.Root>
	</div>
</section>
