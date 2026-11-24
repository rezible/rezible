import type { ParamMatcher } from "@sveltejs/kit";

export type SignalViewParam = undefined | "events";
const params = new Set([undefined, "events"]);
export const match = ((param?: string): param is SignalViewParam => params.has(param)) satisfies ParamMatcher;
