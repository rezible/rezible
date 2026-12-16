<script lang="ts">
	import RiMoreLine from "remixicon-svelte/icons/more-line";

	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import * as DropdownMenu from "$components/ui/dropdown-menu";
	import { Spinner } from "$components/ui/spinner";
	import {
		formatErrorRate,
		readEstimateText,
		verificationFailureText,
		watchStatus,
	} from "$features/system/lib/watches/watches";
	import type { AutoWatchDefinition, AutoWatchLabelMatcher } from "$lib/api";

	import { useEntityViewController } from "../controller.svelte";
	import Watches from "../watches/Watches.svelte";

	type Props = {
		definition: AutoWatchDefinition;
	};
	const { definition }: Props = $props();

	const ctrl = useEntityViewController();

	const attributes = $derived(definition.attributes);
	const errorRatio = $derived(attributes.check.providerRead?.errorRatio);
	const status = $derived(watchStatus(definition));
	const verification = $derived(attributes.verification);
	const failureText = $derived(verification ? verificationFailureText(verification) : "");
	const disabled = $derived(status.status === "disabled");
	const canChange = $derived(ctrl.canEdit && !disabled);
	const canEnable = $derived(ctrl.canEdit && disabled);
	const verifying = $derived(ctrl.verifyingId === definition.id);
	const settingMode = $derived(ctrl.settingModeId === definition.id);
	const settingEnabled = $derived(ctrl.settingEnabledId === definition.id);
	const noticesEnabled = $derived(attributes.mode === "notices_enabled");

	function matcherText(matchers: AutoWatchLabelMatcher[]) {
		const parts: string[] = [];
		for (const matcher of matchers) {
			const op = matcher.op === "regex" ? "=~" : "=";
			parts.push(`${matcher.label}${op}"${matcher.value}"`);
		}
		return parts.join(", ");
	}

	const requestsText = $derived.by(() => {
		if (!errorRatio) {
			return "";
		}
		const matchers = matcherText(errorRatio.serviceMatchers);
		return `${errorRatio.requestMetric}{${matchers}}`;
	});
	const errorsText = $derived.by(() => {
		if (!errorRatio) {
			return "";
		}
		if (errorRatio.errorKind === "label_match") {
			return `requests with ${matcherText(errorRatio.errorMatchers)}`;
		}
		return errorRatio.errorMetric;
	});
</script>

<div class="flex flex-col gap-2 py-3">
	<div class="flex items-start justify-between gap-3">
		<div class="flex min-w-0 flex-col gap-1">
			<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
				<h3 class="text-sm font-medium">{attributes.title}</h3>
				<span class="text-sm text-muted-foreground">
					{ctrl.environmentName(attributes.scope.environmentId)}
				</span>
				<Badge variant={status.variant}>{status.label}</Badge>
				<Badge variant="outline">{noticesEnabled ? "Notices enabled" : "Shadow"}</Badge>
			</div>
			{#if attributes.reasoning}
				<p class="text-sm text-muted-foreground">{attributes.reasoning}</p>
			{/if}
			<p class="text-xs text-muted-foreground">{status.description}</p>
		</div>
		{#if canChange}
			<div class="flex shrink-0 items-center gap-2">
				<Button variant="outline" size="sm" onclick={() => ctrl.openEdit(definition)}>Edit</Button>
				<DropdownMenu.Root>
					<DropdownMenu.Trigger>
						{#snippet child({ props })}
							<Button
								{...props}
								size="icon-sm"
								variant="outline"
								aria-label={`More actions for ${attributes.title}`}
								disabled={verifying || settingMode || settingEnabled}
							>
								{#if verifying || settingMode || settingEnabled}
									<Spinner />
								{:else}
									<RiMoreLine />
								{/if}
							</Button>
						{/snippet}
					</DropdownMenu.Trigger>
					<DropdownMenu.Content align="end" class="w-48">
						<DropdownMenu.Item onSelect={() => ctrl.verify(definition)}>
							Verify again
						</DropdownMenu.Item>
						<DropdownMenu.Item
							onSelect={() =>
								ctrl.setMode(definition, noticesEnabled ? "shadow" : "notices_enabled")}
						>
							{noticesEnabled ? "Return to shadow" : "Enable notices"}
						</DropdownMenu.Item>
						<DropdownMenu.Separator />
						<DropdownMenu.Item onSelect={() => ctrl.setEnabled(definition, false)}>
							Disable
						</DropdownMenu.Item>
					</DropdownMenu.Content>
				</DropdownMenu.Root>
			</div>
		{:else if canEnable}
			<Button
				variant="outline"
				size="sm"
				disabled={settingEnabled}
				onclick={() => ctrl.setEnabled(definition, true)}
			>
				{#if settingEnabled}
					<Spinner />
				{/if}
				Enable
			</Button>
		{/if}
	</div>

	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
		<dt class="text-muted-foreground">Requests</dt>
		<dd class="wrap-anywhere font-mono">{requestsText}</dd>
		<dt class="text-muted-foreground">Errors</dt>
		<dd class="wrap-anywhere font-mono">{errorsText}</dd>
		{#if ctrl.readEstimate}
			<dt class="text-muted-foreground">Reads</dt>
			<dd>{readEstimateText(ctrl.readEstimate)}</dd>
		{/if}
	</dl>

	{#if verification}
		{#if verification.verified}
			<p class="text-xs">
				Last hour: {verification.seriesCount} series, {Math.round(verification.requests)} requests,
				{formatErrorRate(verification.errorRate)} errors.
			</p>
		{:else}
			<p class="text-xs text-destructive">{failureText}</p>
		{/if}
	{/if}

	<Watches definitionId={definition.id} />
</div>
