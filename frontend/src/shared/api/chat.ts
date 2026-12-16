import { ApiError, apiBase, request } from "./http";

export interface ChatAttachment {
  id: number;
  kind: "file" | "image";
  name: string;
  mime: string;
  size: number;
  width?: number;
  height?: number;
  has_preview: boolean;
  preview_width?: number;
  preview_height?: number;
  created_at: string;
}

export interface ChatMessage {
  id: number;
  sender_id: number;
  recipient_id: number;
  body: string;
  attachments: ChatAttachment[];
  read: boolean;
  read_at?: string;
  created_at: string;
}

export interface ChatConversation {
  partner_id: number;
  partner_name: string;
  partner_online: boolean;
  partner_avatar_updated_at?: string;
  last_message_id: number;
  last_sender_id: number;
  last_body: string;
  last_attachment?: "file" | "image";
  last_created_at: string;
  unread: number;
}

export interface ChatUser {
  id: number;
  username: string;
  online: boolean;
  avatar_updated_at?: string;
}

export interface ChatStreamMessage {
  id: number;
  sender_id: number;
  sender_name: string;
  recipient_id: number;
  body: string;
  attachments: ChatAttachment[];
  created_at: string;
}

export function listChatUsers() {
  return request<{ items: ChatUser[]; count: number }>("/api/chat/users");
}

export function listChatConversations() {
  return request<{ items: ChatConversation[]; count: number }>("/api/chat/conversations");
}

export function fetchChatMessages(withId: number, before?: number, limit?: number) {
  const params = new URLSearchParams({ with: String(withId) });
  if (before && before > 0) params.set("before", String(before));
  if (limit && limit > 0) params.set("limit", String(limit));
  return request<{ with: number; items: ChatMessage[]; count: number }>(`/api/chat/messages?${params.toString()}`);
}

export function sendChatMessage(to: number, body: string, attachments: number[] = []) {
  return request<{ message: ChatMessage; delivered: number }>("/api/chat/messages", {
    method: "POST",
    body: JSON.stringify({ to, body, attachments }),
  });
}

export function markChatRead(withId: number) {
  return request<{ deleted: boolean }>(`/api/chat/read?with=${encodeURIComponent(withId)}`, {
    method: "POST",
  });
}

export function clearChatConversation(withId: number) {
  return request<{ with: number; deleted: number }>(`/api/chat/messages?with=${encodeURIComponent(withId)}`, {
    method: "DELETE",
  });
}

export function chatAttachmentURL(id: number, preview = false) {
  return `${apiBase}/api/chat/attachments/${id}${preview ? "/preview" : ""}`;
}

export function deleteChatAttachment(id: number) {
  return request<{ deleted: boolean }>(`/api/chat/attachments/${id}`, { method: "DELETE" });
}

// The upload needs the browser to report progress, so it goes through XHR: fetch
// still has no portable upload-progress event.
export function uploadChatAttachment(file: File, onProgress?: (percent: number) => void) {
  return new Promise<ChatAttachment>((resolve, reject) => {
    const name = encodeURIComponent(file.name || "file");
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `${apiBase}/api/chat/attachments?name=${name}`);
    xhr.withCredentials = true;
    xhr.setRequestHeader("Content-Type", file.type || "application/octet-stream");
    xhr.upload.onprogress = (event) => {
      if (!onProgress || !event.lengthComputable || event.total <= 0) return;
      onProgress(Math.min(100, Math.round((event.loaded / event.total) * 100)));
    };
    xhr.onerror = () => reject(new ApiError(0, "network error"));
    xhr.onabort = () => reject(new ApiError(0, "upload aborted"));
    xhr.onload = () => {
      let payload: any;
      if (xhr.responseText) {
        try {
          payload = JSON.parse(xhr.responseText);
        } catch {
          reject(new ApiError(xhr.status, "non-JSON response"));
          return;
        }
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(payload?.attachment as ChatAttachment);
        return;
      }
      reject(new ApiError(xhr.status, payload?.error?.message || xhr.statusText, payload?.error?.code));
    };
    xhr.send(file);
  });
}
