import { apiGet, apiPost, apiPut, apiFetch, apiUpload } from "./apiClient";
import { B4Config, SetTemplate } from "@models/config";
import {
  DdnsStatus,
  GeoFileInfo,
  GeodatDownloadResult,
  GeodatFileType,
  GeodatRemoveResult,
  GeodatSource,
  GeodatUploadResult,
  SystemAddresses,
  SystemInfo,
} from "@b4.settings";

// Config API
export const configApi = {
  get: () => apiGet<B4Config>("/api/config"),
  save: (config: B4Config) =>
    apiFetch<void>("/api/config", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(config),
    }),
  reset: () => apiPost<void>("/api/config/reset"),
  saveNewSetTemplate: (template: SetTemplate) =>
    apiPut<{ new_set_template: SetTemplate | null }>(
      "/api/ui/new-set-template",
      template,
    ),
};

// Geodat API
export const geodatApi = {
  sources: () => apiGet<GeodatSource[]>("/api/geodat/sources"),
  info: (path: string) =>
    apiGet<GeoFileInfo>(`/api/geodat/info?path=${encodeURIComponent(path)}`),
  download: (destPath: string, geositeUrl?: string, geoipUrl?: string) =>
    apiPost<GeodatDownloadResult>("/api/geodat/download", {
      geosite_url: geositeUrl ?? "",
      geoip_url: geoipUrl ?? "",
      destination_path: destPath,
    }),
  remove: (type: GeodatFileType | "both") =>
    apiPost<GeodatRemoveResult>("/api/geodat/remove", { type }),
  upload: (file: File, type: "geosite" | "geoip", destPath: string) => {
    const formData = new FormData();
    formData.append("file", file);
    formData.append("type", type);
    formData.append("destination_path", destPath);
    return apiUpload<GeodatUploadResult>("/api/geodat/upload", formData);
  },
};

// System API
export const systemApi = {
  info: () => apiGet<SystemInfo>("/api/system/info"),
  addresses: (probePublic = false) =>
    apiGet<SystemAddresses>(
      probePublic ? "/api/system/addresses?public=1" : "/api/system/addresses",
    ),
};

export const ddnsApi = {
  status: () => apiGet<DdnsStatus>("/api/integration/ddns"),
};
