import { request } from "./http";
import type { PlatformSettings, PlatformSettingsResponse } from "./types";

export function getPlatformSettings() {
  return request<PlatformSettingsResponse>("/api/settings");
}

export function updatePlatformSettings(payload: PlatformSettings) {
  return request<PlatformSettingsResponse>("/api/settings", {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}
