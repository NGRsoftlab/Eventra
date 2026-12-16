import { request } from "./http";
import type { HttpExchangeRequest, HttpExchangeResponse } from "./types";

export function sendHttpExchange(payload: HttpExchangeRequest) {
  return request<HttpExchangeResponse>("/api/http/send", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}
