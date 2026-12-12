<script lang="ts">
	import { Badge } from "$components/ui/badge";
	import { Button } from "$components/ui/button";
	import { Spinner } from "$components/ui/spinner";
	import {
		formatErrorRate,
		readEstimateText,
		verificationFailureText,
		watchStatus,
	} from "$features/services/lib/watches";
	import type { AutoWatchDefinition, AutoWatchLabelMatcher } from "$lib/api";

	import { useServiceViewController } from "../controller.svelte";
	import Watches from "../watches/Watches.svelte";

	type Props = {
		definition: AutoWatchDefinition;
	};
	const { definition }: Props = $props();

	const ctrl = useServiceViewController();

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

<div class="flex flex-col gap-3 py-3">
	<div class="flex flex-wrap items-start justify-between gap-2">
		<div class="flex min-w-0 flex-col gap-1">
			<div class="flex flex-wrap items-center gap-2">
				<span class="font-medium">{attributes.title}</span>
				<span class="text-sm text-muted-foreground">
					{ctrl.environmentName(attributes.scope.environmentId)}
				</span>
				<Badge variant={status.variant}>{status.label}</Badge>
				<Badge variant="outline">{noticesEnabled ? "Notices enabled" : "Shadow"}</Badge>
			</div>
			{#if attributes.reasoning}
				<p class="text-sm">{attributes.reasoning}</p>
			{/if}
			<p class="text-xs text-muted-foreground">{status.description}</p>
			<p class="text-xs text-muted-foreground">
				{#if noticesEnabled}
					A confirmed regression on a new deployment opens a situation.
				{:else}
					No notices. Enable them after reviewing finished watches below.
				{/if}
			</p>
		</div>
		{#if canChange}
			<div class="flex gap-2">
				<Button
					variant="outline"
					size="sm"
					disabled={verifying}
					onclick={() => ctrl.verify(definition)}
				>
					{#if verifying}
						<Spinner />
					{/if}
					Verify again
				</Button>
				<Button variant="outline" size="sm" onclick={() => ctrl.openEdit(definition)}>Edit</Button>
				<Button
					variant="outline"
					size="sm"
					disabled={settingMode}
					onclick={() => ctrl.setMode(definition, noticesEnabled ? "shadow" : "notices_enabled")}
				>
					{#if settingMode}
						<Spinner />
					{/if}
					{noticesEnabled ? "Return to shadow" : "Enable notices"}
				</Button>
				<Button
					variant="outline"
					size="sm"
					disabled={settingEnabled}
					onclick={() => ctrl.setEnabled(definition, false)}
				>
					{#if settingEnabled}
						<Spinner />
					{/if}
					Disable
				</Button>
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
