<script lang="ts">
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import InlineAlert from "$components/layout/error-alert/ErrorAlert.svelte";
	import LoadingQueryWrapper from "$components/layout/loading-query-wrapper/LoadingQueryWrapper.svelte";

	import { initReviewDraftController } from "./controller.svelte";

	const draft = initReviewDraftController();
</script>

<section class="flex flex-col gap-3" aria-label="Draft">
	<div class="flex items-center justify-between gap-2">
		<h2 class="font-semibold">Draft</h2>
		{#if draft.frozen}
			<Badge variant="outline">Review closed</Badge>
		{/if}
	</div>
	<p class="text-xs text-muted-foreground">
		Assembled from the incident's recorded evidence. Insert what helps; nothing is added to the report on
		its own.
	</p>
	<InlineAlert error={draft.confirmError} dismissable={false} />
	<LoadingQueryWrapper query={draft.draftQuery}>
		{#snippet view()}
			{#if draft.rows.length === 0}
				<p class="text-sm text-muted-foreground">There is no recorded evidence to draft from yet.</p>
			{:else}
				<ul class="flex flex-col gap-3">
					{#each draft.rows as row (row.key)}
						<li class="flex flex-col gap-1 rounded-md border border-border p-3 text-sm">
							<div class="flex items-start justify-between gap-2">
								<span class="min-w-0 font-medium">{row.title}</span>
								<span class="shrink-0 text-xs text-muted-foreground">{row.sectionTitle}</span>
							</div>
							<ul class="flex flex-col gap-1 text-muted-foreground">
								{#each row.lines as line, index (index)}
									<li class="break-words">{line}</li>
								{/each}
							</ul>
							<div class="flex flex-wrap items-center gap-2 pt-1">
								{#if draft.canInsert(row)}
									<Button variant="outline" size="sm" onclick={() => draft.insert(row)}>
										Insert
									</Button>
								{/if}
								{#if row.takeaway}
									{#if row.takeaway.state === "confirmed"}
										<Badge variant="secondary">
											Confirmed by {row.takeaway.confirmedBy}
										</Badge>
									{:else if row.takeaway.state === "confirmable"}
										<Button
											variant="outline"
											size="sm"
											disabled={draft.confirmPending}
											onclick={() => draft.confirm(row)}
										>
											Confirm takeaway
										</Button>
									{:else}
										<span class="text-xs text-muted-foreground">Not confirmed</span>
									{/if}
								{/if}
								<span class="ml-auto text-xs text-muted-foreground">
									{row.citationCount}
									{row.citationCount === 1 ? "source" : "sources"}
								</span>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
		{/snippet}
	</LoadingQueryWrapper>
</section>
