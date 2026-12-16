import type { Pagination } from "@rezible/api-client-ts";

export type ResponsePage<T> = {
	readonly $schema?: string;
	data: T[];
	pagination: Pagination;
};

export const getNextPageParam = (lastPage: unknown) => {
	const { page, pageSize, total } = (lastPage as ResponsePage<unknown>).pagination;
	return page * pageSize < total ? page + 1 : undefined;
};
