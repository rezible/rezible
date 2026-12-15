import { onDestroy } from "svelte";
import type { z } from "zod";
import { goto } from "$app/navigation";
import { page } from "$app/state";

const DEBOUNCE_MS = 300;

type FilterValues = Record<string, string>;

/**
 * A list page's filters, kept in the URL.
 *
 * `values` follows the controls as they change and `committed` is what the URL, and so the list query, holds.
 * Changes to `debounce` fields (typed text) reach the URL once input pauses; every other change, and `clear`,
 * reaches it at once. Each write also drops the `page` parameter, so a filter change and the return to the first
 * page are one navigation.
 *
 * The schema must give every field a default and a catch, so any URL parses.
 */
export class ListFilters<F extends FilterValues> {
	private schema: z.ZodType<F>;
	private debounced: ReadonlySet<string>;
	private defaults: F;
	private pending = $state<Partial<F>>({});
	private timer: ReturnType<typeof setTimeout> | undefined;

	constructor(schema: z.ZodType<F>, options: { debounce?: (keyof F & string)[] } = {}) {
		this.schema = schema;
		this.debounced = new Set(options.debounce);
		this.defaults = schema.parse({});

		onDestroy(() => {
			clearTimeout(this.timer);
		});
	}

	committed = $derived.by(() => this.schema.parse(Object.fromEntries(page.url.searchParams)));
	values = $derived({ ...this.committed, ...this.pending } as F);

	/** Controls that differ from their defaults; drives the filter card's badge and Clear filters. */
	activeCount = $derived(this.countActive(this.values));
	/** Whether the URL, and so the listed data, is filtered; drives the empty state. */
	committedActive = $derived(this.countActive(this.committed) > 0);
	/** Changes whenever the committed filters do. */
	key = $derived(JSON.stringify(this.committed));

	update = (patch: Partial<F>) => {
		this.pending = { ...this.pending, ...patch };
		clearTimeout(this.timer);

		const onlyDebounced = Object.keys(patch).every((name) => this.debounced.has(name));
		if (onlyDebounced) {
			this.timer = setTimeout(() => this.commit(), DEBOUNCE_MS);
		} else {
			this.commit();
		}
	};

	clear = () => {
		this.pending = { ...this.defaults };
		clearTimeout(this.timer);
		this.commit();
	};

	private countActive(filters: F) {
		const names = Object.keys(this.defaults);
		return names.filter((name) => filters[name].trim() !== this.defaults[name]).length;
	}

	private async commit() {
		const next = { ...this.committed, ...this.pending };
		const url = new URL(page.url);
		for (const name of Object.keys(this.defaults)) {
			if (next[name] === this.defaults[name]) {
				url.searchParams.delete(name);
			} else {
				url.searchParams.set(name, next[name]);
			}
		}
		url.searchParams.delete("page");

		const committing = this.pending;
		await goto(url, { keepFocus: true, noScroll: true });

		// Edits made while navigating stay pending for the next write.
		if (this.pending === committing) {
			this.pending = {};
		}
	}
}
