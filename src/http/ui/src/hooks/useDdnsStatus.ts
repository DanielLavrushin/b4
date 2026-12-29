import { useQuery } from "@tanstack/react-query";
import { ddnsApi } from "@api/settings";

const STATUS_POLL_MS = 5000;

export function useDdnsStatus(enabled: boolean) {
  return useQuery({
    queryKey: ["integration", "ddns"],
    queryFn: ddnsApi.status,
    enabled,
    refetchInterval: STATUS_POLL_MS,
    retry: false,
  });
}
