<script lang="ts">
	import type { Snippet } from "svelte";
	import RiArrowRightSLine from "remixicon-svelte/icons/arrow-right-s-line";
	import type { StatusPresentation } from "$components/common/status-badge/status";
	import StatusBadge from "$components/common/status-badge/StatusBadge.svelte";

	type Props = {
		title: string;
		/** The whole row links here. */
		href?: string;
		/** Visible action label sharing the row's single destination link (suppresses the trailing chevron). */
		actionLabel?: string;
		/** Optional muted summary under the title. Replaced by `body` when given. */
		summary?: string;
		body?: Snippet;
		/** Leads the metadata line, as an icon and toned label. */
		status?: StatusPresentation;
		/** Optional human reference such as INC-3, shown muted before the title. */
		reference?: string;
		/** Optional leading column, top-aligned with the title, for the record's most important attribute. */
		lead?: Snippet;
		/** Further facts after the status. Wrap each fact in `ListRowFact`. */
		facts?: Snippet;
		/** Optional right-hand slot (e.g. action label or secondary cue). */
		aside?: Snippet;
		/** Reserve the trailing chevron column when this row is non-navigable so trailing items stay aligned. */
		reserveChevron?: boolean;
	};

	const {
		title,
		href,
		actionLabel,
		summary,
		body,
		status,
		reference,
		lead,
		facts,
		aside,
		reserveChevron = false,
	}: Props = $props();

	const showChevron = $derived(Boolean(href) && !actionLabel);
</script>

{#snippet titleText()}
	{#if reference}
		<span class="mr-1.5 font-normal text-muted-foreground">{reference}</span>
	{/if}
	{title}
{/snippet}

<!-- The title link stretches over the row; controls inside the row are lifted above it. -->
<li
	class="relative flex min-h-[60px] items-center gap-3 px-4 py-3 transition-colors duration-150 has-[a[data-row-link]:hover]:bg-muted/50 has-[a[data-row-link]:focus-visible]:outline-2 has-[a[data-row-link]:focus-visible]:-outline-offset-2 has-[a[data-row-link]:focus-visible]:outline-ring [&_:is(button,[data-slot=button],[data-slot=status-badge][tabindex])]:relative"
>
	{#if lead}
		<div class="flex shrink-0 self-start">
			{@render lead()}
		</div>
	{/if}

	<div class="flex min-w-0 flex-1 flex-col gap-1">
		{#if href}
			<a data-row-link {href} class="type-title line-clamp-2 outline-none after:absolute after:inset-0">
				{#if actionLabel}
					<span class="sr-only">{actionLabel}:</span>
				{/if}
				{@render titleText()}
			</a>
		{:else}
			<p class="type-title line-clamp-2">{@render titleText()}</p>
		{/if}

		{#if body}
			{@render body()}
		{:else if summary}
			<p class="line-clamp-2 text-xs leading-relaxed text-muted-foreground">{summary}</p>
		{/if}

		{#if status || facts}
			<div
				class="row-facts flex min-h-5 flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-muted-foreground"
			>
				{#if status}
					<StatusBadge {status} variant="inline" />
				{/if}
				{@render facts?.()}
			</div>
		{/if}
	</div>

	{#if aside || actionLabel}
		<div class="flex shrink-0 flex-col items-end justify-center gap-1 text-xs text-muted-foreground">
			{#if actionLabel}
				<span aria-hidden="true" class="text-xs font-medium text-primary">
					{actionLabel}
				</span>
			{/if}
			{@render aside?.()}
		</div>
	{/if}

	{#if showChevron}
		<RiArrowRightSLine class="size-4 shrink-0 text-muted-foreground/60" aria-hidden="true" />
	{:else if reserveChevron}
		<span class="size-4 shrink-0" aria-hidden="true"></span>
	{/if}
</li>

<style>
	/* A fact after another item leads with a separator drawn inside it, so the two wrap together. */
	.row-facts > :global(* + [data-slot="list-row-fact"])::before {
		content: "·";
		content: "·" / "";
	}
</style>
