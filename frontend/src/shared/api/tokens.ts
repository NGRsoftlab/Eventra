import { request } from "./http";

export interface AccessToken {
  id: number;
  name: string;
  hint: string;
  expires_at?: string;
  last_used_at?: string;
  created_at: string;
}

export interface AccessTokenList {
  items: AccessToken[];
  count: number;
  limit: number;
}

export interface IssuedAccessToken {
  item: AccessToken;
  token: string;
}

export function listAccessTokens() {
  return request<AccessTokenList>("/api/profile/tokens");
}

export function createAccessToken(name: string, expiresInDays: number) {
  return request<IssuedAccessToken>("/api/profile/tokens", {
    method: "POST",
    body: JSON.stringify({ name, expires_in_days: expiresInDays }),
  });
}

export function revokeAccessToken(id: number) {
  return request<{ deleted: boolean }>(`/api/profile/tokens/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}
