import { goto } from "$app/navigation";
import { resolve } from "$app/paths";
import { createQuery } from "@tanstack/svelte-query";
import { getInvestigationBudgetOptions, type ApiError } from "$lib/api";
import { useUserSessionState } from "$lib/user-session.svelte";
import { budgetUsageMessage } from "$features/situations/lib/budget";
import { Context, watch } from "runed";

export class OrganizationSettingsViewController {
	session = useUserSessionState();

	orgName = $derived(this.session.org?.attributes.name ?? "");
	isOrgAdmin = $derived(this.session.isAdmin);

	budgetQuery = createQuery(() => ({
		...getInvestigationBudgetOptions({ path: { id: this.session.org?.id ?? "" } }),
		enabled: !!this.session.org,
	}));
	budgetLoading = $derived(this.budgetQuery.isPending);
	budgetError = $derived(this.budgetQuery.error as ApiError | null);
	/** The usage line, once the budget has loaded. */
	budgetUsage = $derived.by(() => {
		const budget = this.budgetQuery.data?.data;
		if (!budget) {
			return undefined;
		}
		return budgetUsageMessage(budget);
	});

	// constructor() {
	// 	watch(
	// 		() => this.session.ready && !this.session.isAdmin,
	// 		(shouldRedirect) => {
	// 			if (shouldRedirect) goto(resolve("/settings/user"));
	// 		}
	// 	);
	// }
}

const ctx = new Context<OrganizationSettingsViewController>("OrganizationSettingsViewController");

export const initOrganizationSettingsViewController = () => ctx.set(new OrganizationSettingsViewController());
