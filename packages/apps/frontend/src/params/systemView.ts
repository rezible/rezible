import type { ParamMatcher } from "@sveltejs/kit";

export type SystemViewParam = undefined | "catalogue" | "matches" | "changes" | "saved-views";

const views = new Set<string | undefined>([undefined, "catalogue", "matches", "changes", "saved-views"]);

export const isSystemViewParam = (param: string | undefined): param is SystemViewParam => views.has(param);

export const match = ((param?: string): param is SystemViewParam =>
	isSystemViewParam(param)) satisfies ParamMatcher;
