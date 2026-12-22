import { queryOptions, useQuery } from "@tanstack/react-query";
import { systemApi } from "@api/settings";

const ENGINE_FAILURE_RECHECK_MS = 15 * 1000;

export const systemInfoQuery = queryOptions({
  queryKey: ["system", "info"],
  queryFn: () => systemApi.info(),
  retry: false,
  refetchInterval: (query) =>
    query.state.data?.engine_failure ? ENGINE_FAILURE_RECHECK_MS : false,
});

export function useSystemInfo(staleTime = 0) {
  return useQuery({ ...systemInfoQuery, staleTime });
}
