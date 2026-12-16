import { request } from "./http";

export type HttpShareTarget = {
  id: number;
  username: string;
};

export type HttpShareResult = {
  shared: number;
  skipped: number;
  recipient: string;
};

export function fetchHttpShareTargets() {
  return request<{ items: HttpShareTarget[]; count: number }>("/api/http/share-targets");
}

export function shareHttpRequests(recipientID: number, clientIDs: string[]) {
  return request<HttpShareResult>("/api/http/profile/share", {
    method: "POST",
    body: JSON.stringify({ recipient_id: recipientID, client_ids: clientIDs }),
  });
}
