import { createQuery } from "@tanstack/svelte-query";
import { getInvestigationBudgetOptions } from "$lib/api";
import { useUserSessionState } from "$lib/user-session.svelte";
import { budgetUsageMessage } from "$features/situations/lib/budget";
import { Context } from "runed";

export class OrganizationSettingsViewController {
	session = useUserSessionState();

	orgName = $derived(this.session.org?.attributes.name ?? "");
	isOrgAdmin = $derived(this.session.isAdmin);

	budgetQuery = createQuery(() => ({
		...getInvestigationBudgetOptions({ path: { id: this.session.org?.id ?? "" } }),
		enabled: !!this.session.org,
	}));
	/** The usage line, once the budget has loaded. */
	budgetUsage = $derived.by(() => {
		const budget = this.budgetQuery.data?.data;
		if (!budget) {
			return undefined;
		}
		return budgetUsageMessage(budget);
	});
}

const ctx = new Context<OrganizationSettingsViewController>("OrganizationSettingsViewController");

export const initOrganizationSettingsViewController = () => ctx.set(new OrganizationSettingsViewController());
