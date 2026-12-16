import { resolve } from "$app/paths";

/** The detail page of a knowledge entity of any kind. */
export function entityHref(id: string) {
	return resolve("/system/entities/[id]", { id });
}
