<script lang="ts">
	import RiCloseLine from "remixicon-svelte/icons/close-line";

	import { Button } from "$components/ui/button";
	import { Checkbox } from "$components/ui/checkbox";
	import { Input } from "$components/ui/input";
	import * as NativeSelect from "$components/ui/native-select";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";

	import { followUpTaskKinds, initFollowUpTasksController } from "./controller.svelte";

	const tasks = initFollowUpTasksController();
</script>

<section class="flex flex-col gap-3" aria-label="Follow-up tasks">
	<h2 class="font-semibold">Follow-up tasks</h2>
	<InlineAlert error={tasks.error} dismissable={false} />
	<LoadingQueryWrapper query={tasks.tasksQuery}>
		{#snippet view()}
			{#if tasks.rows.length === 0}
				<p class="text-sm text-muted-foreground">No follow-up tasks yet.</p>
			{:else}
				<ul class="flex flex-col gap-2">
					{#each tasks.rows as row (row.id)}
						<li class="flex items-start gap-2 text-sm">
							<Checkbox
								checked={row.done}
								disabled={tasks.pending}
								aria-label="Done: {row.title}"
								onCheckedChange={() => tasks.toggleDone(row)}
							/>
							<div class="flex min-w-0 flex-1 flex-col">
								<span class={row.done ? "text-muted-foreground line-through" : ""}>
									{row.title}
								</span>
								<span class="text-xs text-muted-foreground">
									{row.kindLabel}
									{#if row.ticketUrl}
										·
										<a
											class="underline"
											href={row.ticketUrl}
											target="_blank"
											rel="noreferrer"
										>
											Ticket
										</a>
									{/if}
								</span>
							</div>
							<Button
								variant="ghost"
								size="icon-sm"
								aria-label="Remove {row.title}"
								disabled={tasks.pending}
								onclick={() => tasks.remove(row)}
							>
								<RiCloseLine />
							</Button>
						</li>
					{/each}
				</ul>
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
	<form
		class="flex flex-col gap-2"
		onsubmit={(event) => {
			event.preventDefault();
			tasks.add();
		}}
	>
		<Input placeholder="What should change?" aria-label="Task" bind:value={tasks.title} />
		<div class="flex gap-2">
			<NativeSelect.Root
				aria-label="Kind"
				value={tasks.kind}
				onchange={(event) => tasks.setKind(event.currentTarget.value)}
			>
				{#each followUpTaskKinds as option (option.kind)}
					<NativeSelect.Option value={option.kind}>{option.label}</NativeSelect.Option>
				{/each}
			</NativeSelect.Root>
			<Input
				type="url"
				placeholder="Ticket link (optional)"
				aria-label="Ticket link"
				bind:value={tasks.ticketUrl}
			/>
		</div>
		<Button type="submit" variant="outline" size="sm" disabled={!tasks.canAdd}>Add task</Button>
	</form>
</section>
