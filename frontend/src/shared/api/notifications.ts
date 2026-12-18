import { request } from "./http";
import type { NotificationMessage, NotificationList } from "./types";

export function getNotifications(limit = 50) {
  return request<NotificationList>(`/api/notifications?limit=${limit}`);
}

export function markNotificationRead(id: number) {
  return request<NotificationMessage>(`/api/notifications/${id}/read`, { method: "POST" });
}
