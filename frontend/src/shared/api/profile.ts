import { apiBase, request } from "./http";

export interface AvatarResponse {
  user_id: number;
  image: string;
  avatar_updated_at: string;
}

// Версия в query-параметре выбивает картинку из кеша браузера сразу после
// загрузки новой: сам путь у аватарки не меняется.
export function avatarURL(userId: number, updatedAt?: string | null) {
  if (!updatedAt) return "";
  return `${apiBase}/api/avatars/${encodeURIComponent(userId)}?v=${encodeURIComponent(updatedAt)}`;
}

export function uploadAvatar(file: Blob) {
  return request<AvatarResponse>("/api/profile/avatar", {
    method: "PUT",
    headers: { "Content-Type": file.type || "application/octet-stream" },
    body: file,
  });
}

export function deleteAvatar() {
  return request<{ deleted: boolean }>("/api/profile/avatar", {
    method: "DELETE",
  });
}
