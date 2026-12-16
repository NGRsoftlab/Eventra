import { request } from "./http";
import type { AuthUser, HealthResponse } from "./types";

export function getMe() {
  return request<{ user: AuthUser }>("/api/auth/me");
}

export function login(username: string, password: string) {
  return request<{ user: AuthUser }>("/api/auth/login", {
    method: "POST",
    body: JSON.stringify({ username, password }),
  });
}

export function logout() {
  return request<HealthResponse>("/api/auth/logout", { method: "POST" });
}

export function changeOwnPassword(payload: { current_password: string; new_password: string }) {
  return request<{ user: AuthUser }>("/api/auth/password", {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}
