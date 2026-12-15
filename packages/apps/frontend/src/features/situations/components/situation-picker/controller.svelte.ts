import { Debounced, type Getter } from "runed";
import { listSituationsOptions, type SituationSummary, type SituationSummaryAttributes } from "$lib/api";
import { createPaginatedQuery } from "$lib/api/queryPaginator.svelte";
import { situationSearchFilter } from "$features/situations/lib/filters";
import { situationStatus } from "$features/situations/lib/status";

const PICKER_PAGE_SIZE = 10;
const SEARCH_DEBOUNCE_MS = 250;

export type SituationPickerOption = {
	id: string;
	title: string;
	status: ReturnType<typeof situationStatus>;
	openedAt: string;
	situation: SituationSummary;
};

/** Which situations a picker offers. */
export type SituationPickerScope = {
	stages: SituationSummaryAttributes["stage"][];
	/** Leave unset to offer muted and unmuted situations. */
	muted?: boolean;
};

const raisedAndWatching: SituationPickerScope = { stages: ["raised", "candidate"], muted: false };

/**
 * Situations in the scope matching a search, other than the excluded one, in the environment when one is given.
 * By default, raised and watching ones.
 */
export class SituationPickerController {
	search = $state("");
	private debouncedSearch = new Debounced(() => this.search, SEARCH_DEBOUNCE_MS);
	private getExcludedId: Getter<string | undefined>;
	private getEnvironmentId: Getter<string | undefined>;
	private scope = $state(raisedAndWatching);
	private preview: ReturnType<typeof this.createPreview>;

	private get query() {
		return this.preview.query;
	}

	isLoading = $derived(this.query.isPending && !this.query.data);
	isError = $derived(this.query.isError && !this.query.data);
	options = $derived(this.getOptions());

	/** Without an environment, situations in every environment are offered. */
	constructor(
		getExcludedId: Getter<string | undefined>,
		scope = raisedAndWatching,
		getEnvironmentId: Getter<string | undefined> = () => undefined
	) {
		this.getExcludedId = getExcludedId;
		this.scope = scope;
		this.getEnvironmentId = getEnvironmentId;

		// The query reads its options immediately, so it is created once the getters above are assigned.
		this.preview = this.createPreview();
	}

	private createPreview() {
		return createPaginatedQuery({
			source: "local",
			queryOptions: () =>
				listSituationsOptions({
					query: {
						page: 1,
						pageSize: PICKER_PAGE_SIZE,
						stage: this.scope.stages,
						muted: this.scope.muted,
						search: situationSearchFilter(this.debouncedSearch.current),
						environment: this.getEnvironmentId(),
					},
				}),
		});
	}

	setSearch = (value: string) => {
		this.search = value;
	};

	retry = () => {
		this.query.refetch();
	};

	private getOptions(): SituationPickerOption[] {
		const excludedId = this.getExcludedId();
		const options: SituationPickerOption[] = [];
		for (const situation of this.query.data?.data ?? []) {
			if (situation.id === excludedId) {
				continue;
			}
			options.push({
				id: situation.id,
				title: situation.attributes.title,
				status: situationStatus(situation.attributes),
				openedAt: situation.attributes.openedAt,
				situation,
			});
		}
		return options;
	}
}
