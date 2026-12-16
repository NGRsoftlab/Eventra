import { request } from "./http";
import type { LdapProbeResult, LdapSettingsPayload, LdapSettingsResponse } from "./types";

export function getLdapSettings() {
  return request<LdapSettingsResponse>("/api/settings/ldap");
}

export function updateLdapSettings(payload: LdapSettingsPayload) {
  return request<LdapSettingsResponse>("/api/settings/ldap", {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export function testLdapSettings(payload: LdapSettingsPayload) {
  return request<LdapProbeResult>("/api/settings/ldap/test", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}
