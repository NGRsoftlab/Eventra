import { request } from "./http";
import type { AuthUser, ListResponse, UserRole, UserSource } from "./types";

export function getUsers() {
  return request<ListResponse<AuthUser>>("/api/users");
}

export function createUser(payload: {
  username: string;
  password: string;
  roles: UserRole[];
  active?: boolean;
  source?: UserSource;
}) {
  return request<{ user: AuthUser }>("/api/users", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function setUserRoles(id: number, roles: UserRole[]) {
  return request<{ user: AuthUser }>(`/api/users/${encodeURIComponent(id)}/roles`, {
    method: "PUT",
    body: JSON.stringify({ roles }),
  });
}

export function setUserPassword(id: number, password: string) {
  return request<{ user: AuthUser }>(`/api/users/${encodeURIComponent(id)}/password`, {
    method: "PUT",
    body: JSON.stringify({ password }),
  });
}

export function setUserActive(id: number, active: boolean) {
  return request<{ user: AuthUser }>(`/api/users/${encodeURIComponent(id)}/active`, {
    method: "PUT",
    body: JSON.stringify({ active }),
  });
}

export function broadcastMessage(message: string) {
  return request<{ users: number; delivered: number }>("/api/users/broadcast", {
    method: "POST",
    body: JSON.stringify({ message }),
  });
}

export function deleteUser(id: number) {
  return request<{ deleted: boolean }>(`/api/users/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}
