import { request } from "./http";

export type SnakeDirection = "up" | "down" | "left" | "right";

export interface SnakeLeader {
  user_id: number;
  username: string;
  score: number;
  rank: number;
  updated_at: string;
}

export interface SnakeBoard {
  user_id: number;
  best_score: number;
  rank: number;
  items: SnakeLeader[];
}

export interface SnakeSession {
  session_id: string;
  seed: number;
}

export interface SnakeMove {
  tick: number;
  direction: SnakeDirection;
}

export function getSnakeBoard() {
  return request<SnakeBoard>("/api/profile/snake");
}

export function startSnakeSession() {
  return request<SnakeSession>("/api/profile/snake/session", { method: "POST" });
}

export function submitSnakeReplay(sessionId: string, ticks: number, moves: SnakeMove[]) {
  return request<SnakeBoard>("/api/profile/snake", {
    method: "PUT",
    body: JSON.stringify({ session_id: sessionId, ticks, moves }),
  });
}
