<script lang="ts">
	import ProseText from "$components/common/prose-text/ProseText.svelte";
	import { Badge } from "$components/ui/badge";
	import ContextGroup from "$components/common/context-group/ContextGroup.svelte";
	import Fact from "$components/common/fact-list/Fact.svelte";
	import FactList from "$components/common/fact-list/FactList.svelte";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";
	import Timestamp from "$components/common/timestamp/Timestamp.svelte";
	import type { WhyAssessment, WhyClosure, WhyRaise } from "$features/situations/lib/why";
	import { cn } from "$lib/utils";
	import RiCheckboxBlankCircleLine from "remixicon-svelte/icons/checkbox-blank-circle-line";
	import RiCheckboxCircleFill from "remixicon-svelte/icons/checkbox-circle-fill";
	import { useSituationOverviewController } from "./controller.svelte";

	const controller = useSituationOverviewController();
	const why = $derived(controller.why);

	const raiseActor: Record<WhyRaise["by"], string> = {
		person: "By a person",
		rezible: "Automatically, by this assessment",
		system: "By a system action",
	};
</script>

{#snippet raiseFact(raise: WhyRaise)}
	<Fact label="Raised" layout="stacked">
		<span class="flex flex-col gap-0.5">
			<span>
				{raiseActor[raise.by]} ·
				<Timestamp value={raise.at} style="short" />
			</span>
			{#if raise.reason}
				<span class="text-xs text-muted-foreground wrap-anywhere">Reason: {raise.reason}</span>
			{:else if raise.by !== "rezible"}
				<span class="text-xs text-muted-foreground">No reason was recorded.</span>
			{/if}
		</span>
	</Fact>
{/snippet}

{#snippet closureFact(closure: WhyClosure)}
	<Fact label="Closed" layout="stacked">
		<Timestamp value={closure.at} style="short" />
		{#if closure.reasonLabel}
			· {closure.reasonLabel}
		{/if}
	</Fact>
{/snippet}

{#snippet assessment(assessment: WhyAssessment, note?: string)}
	<div class="flex flex-col gap-3 border-t border-dashed pt-3">
		<div class="flex flex-wrap items-center justify-between gap-2">
			<h3 class="text-sm font-medium">
				{assessment.title} recorded
				<Timestamp value={assessment.judgedAt} style="short" />
			</h3>
			<StatusBadge status={assessment.verdict} />
		</div>
		{#if note}
			<p class="text-xs text-muted-foreground">{note}</p>
		{/if}
		{#if assessment.notice}
			<p class="text-sm">{assessment.notice}</p>
		{/if}

		<ul aria-label="Reasons as recorded" class="flex flex-col gap-2.5">
			{#each assessment.reasons as reason (reason.key)}
				<li class="flex min-w-0 items-start gap-2">
					{#if reason.met}
						<RiCheckboxCircleFill
							class="mt-0.5 size-4 shrink-0 text-foreground"
							aria-hidden="true"
						/>
					{:else}
						<RiCheckboxBlankCircleLine
							class="mt-0.5 size-4 shrink-0 text-muted-foreground"
							aria-hidden="true"
						/>
					{/if}
					<div class="flex min-w-0 flex-col gap-0.5">
						<p class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
							<span
								class={cn(
									reason.cited && "font-semibold",
									!reason.met && "text-muted-foreground"
								)}
							>
								{reason.label}
							</span>
							<span class="sr-only">{reason.met ? "met" : "not met"}</span>
							{#if reason.cited}
								<Badge variant="secondary">Cited</Badge>
							{/if}
						</p>
						{#if reason.detail}
							<p class="text-xs text-muted-foreground wrap-anywhere">{reason.detail}</p>
						{/if}
					</div>
				</li>
			{/each}
		</ul>

		{#if assessment.explanation}
			<div class="flex flex-col gap-1">
				<h4 class="region-label">Explanation</h4>
				{#if assessment.explanationContext}
					<p class="text-xs text-muted-foreground">{assessment.explanationContext}</p>
				{/if}
				<p class="max-w-[72ch] text-sm whitespace-pre-wrap wrap-anywhere">
					<ProseText text={assessment.explanation} />
				</p>
			</div>
		{/if}

		<p class="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
			<span>{assessment.assessedBy}</span>
			{#if assessment.checksAgain}
				<span aria-hidden="true">·</span>
				<span>Rezible checks again as evidence, context and time change.</span>
			{/if}
		</p>
	</div>
{/snippet}

{#if why}
	<ContextGroup id="why-title" title={why.heading}>
		<FactList>
			{#if why.kind === "muted"}
				<Fact label="Muted" layout="stacked">
					<Timestamp value={why.mutedAt} style="short" />
					{#if why.reasonLabel}
						· {why.reasonLabel}
					{/if}
				</Fact>
				{#if why.lastAssessedAt}
					<Fact label="Last assessed" layout="stacked">
						<Timestamp value={why.lastAssessedAt} style="short" />
					</Fact>
				{/if}
			{:else if why.kind === "raised"}
				{@render raiseFact(why.raise)}
			{:else if why.kind === "assessed" || why.kind === "closed-unassessed"}
				{#if why.raise}
					{@render raiseFact(why.raise)}
				{/if}
				{#if why.closure}
					{@render closureFact(why.closure)}
				{/if}
			{/if}
		</FactList>

		{#if why.kind === "pending"}
			<p class="text-sm text-muted-foreground">
				Rezible has not assessed this yet. It checks as evidence, context and time change.
			</p>
		{:else if why.kind === "muted"}
			<p class="text-sm text-muted-foreground">Muted; not being assessed.</p>
		{:else if why.kind === "closed-unassessed"}
			<p class="text-sm text-muted-foreground">No automatic assessment was recorded.</p>
		{:else if why.kind === "raised"}
			{#if why.earlierAssessment}
				{@render assessment(
					why.earlierAssessment,
					"Recorded before the raise; it did not raise this situation."
				)}
			{:else}
				<p class="text-sm text-muted-foreground">No automatic assessment was recorded.</p>
			{/if}
		{:else}
			{@render assessment(why.assessment)}
		{/if}
	</ContextGroup>
{/if}
