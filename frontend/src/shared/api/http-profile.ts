import { request } from "./http";

export type HttpProfileRequestItem = {
  client_id: string;
  name: string;
  payload: unknown;
};

export type HttpProfileVariableItem = {
  name: string;
  value: string;
  enabled: boolean;
};

export type HttpProfile = {
  requests: HttpProfileRequestItem[];
  variables: HttpProfileVariableItem[];
  undecryptable?: number;
};

export function fetchHttpProfile() {
  return request<HttpProfile>("/api/http/profile");
}

export function saveHttpProfileRequests(items: HttpProfileRequestItem[]) {
  return request<HttpProfile>("/api/http/profile/requests", {
    method: "PUT",
    body: JSON.stringify({ items }),
  });
}

export function saveHttpProfileVariables(items: HttpProfileVariableItem[]) {
  return request<HttpProfile>("/api/http/profile/variables", {
    method: "PUT",
    body: JSON.stringify({ items }),
  });
}
