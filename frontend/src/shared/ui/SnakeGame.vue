<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  Crown,
  Keyboard,
  Pause,
  Play,
  RotateCcw,
  Trophy,
  X,
} from "lucide-vue-next";
import {
  getSnakeBoard,
  startSnakeSession,
  submitSnakeReplay,
  type SnakeBoard,
  type SnakeDirection,
  type SnakeLeader,
  type SnakeMove,
} from "../api/snake";
import { useModalDialog } from "./useModalDialog";

type Point = { x: number; y: number };
type GameState = "starting" | "running" | "paused" | "over";

const emit = defineEmits<{ close: [] }>();
const COLUMNS = 70;
const ROWS = 40;
const CELL = 16;
const INITIAL_LENGTH = 4;
const POINTS_PER_FOOD = 10;
const BASE_STEP_MS = 125;
const MIN_STEP_MS = 65;
const dialog = ref<HTMLElement | null>(null);
const board = ref<HTMLElement | null>(null);
const canvas = ref<HTMLCanvasElement | null>(null);
const snake = ref<Point[]>([]);
const food = ref<Point>({ x: 0, y: 0 });
const direction = ref<SnakeDirection>("right");
const pendingDirection = ref<SnakeDirection>("right");
const score = ref(0);
const bestScore = ref(0);
const rank = ref(0);
const currentUserID = ref(0);
const leaders = ref<SnakeLeader[]>([]);
const state = ref<GameState>("starting");
const sessionId = ref<string | null>(null);
const moves = ref<SnakeMove[]>([]);
const ticks = ref(0);
const leaderboardLoading = ref(false);
const leaderboardError = ref("");
const saveError = ref("");
const saving = ref(false);
const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
let randomState = 0;
let animationFrame: number | null = null;
let previousTime = 0;
let accumulator = 0;
let runVersion = 0;
let pendingSaves = 0;
let background: HTMLCanvasElement | null = null;
const submittedSessions = new Set<string>();
const submittingSessions = new Set<string>();

useModalDialog(dialog, () => emit("close"));

const vectors: Record<SnakeDirection, Point> = {
  up: { x: 0, y: -1 },
  down: { x: 0, y: 1 },
  left: { x: -1, y: 0 },
  right: { x: 1, y: 0 },
};

const displayedBest = computed(() => Math.max(bestScore.value, score.value));
const level = computed(() => 1 + Math.floor(score.value / 50));
const stepMs = computed(() => Math.max(MIN_STEP_MS, BASE_STEP_MS - Math.floor(score.value / 50) * 5));
const statusLabel = computed(() => {
  if (state.value === "starting") return "Подготовка поля";
  if (state.value === "over") return "Столкновение";
  if (state.value === "paused") return "Пауза";
  return "В игре";
});

function randomSeed() {
  const value = new Uint32Array(1);
  window.crypto.getRandomValues(value);
  return value[0];
}

function placeFood() {
  const occupied = new Set(snake.value.map((point) => `${point.x}:${point.y}`));
  const free: Point[] = [];
  for (let y = 0; y < ROWS; y++) {
    for (let x = 0; x < COLUMNS; x++) {
      if (!occupied.has(`${x}:${y}`)) free.push({ x, y });
    }
  }
  if (!free.length) return false;
  randomState = (Math.imul(1664525, randomState) + 1013904223) >>> 0;
  food.value = free[randomState % free.length];
  return true;
}

function resetLocal(seed: number) {
  const center = { x: Math.floor(COLUMNS / 2), y: Math.floor(ROWS / 2) };
  snake.value = Array.from({ length: INITIAL_LENGTH }, (_, index) => ({ x: center.x - index, y: center.y }));
  randomState = seed >>> 0;
  direction.value = "right";
  pendingDirection.value = "right";
  score.value = 0;
  ticks.value = 0;
  moves.value = [];
  accumulator = 0;
  previousTime = performance.now();
  placeFood();
  state.value = "running";
  board.value?.focus();
}

function applyBoard(value: SnakeBoard) {
  bestScore.value = value.best_score;
  rank.value = value.rank;
  currentUserID.value = value.user_id;
  leaders.value = value.items;
}

async function loadLeaderboard() {
  leaderboardLoading.value = true;
  try {
    applyBoard(await getSnakeBoard());
    leaderboardError.value = "";
  } catch {
    leaderboardError.value = "Не удалось загрузить рейтинг";
  } finally {
    leaderboardLoading.value = false;
  }
}

async function persist(id: string, tickCount: number, moveLog: SnakeMove[]) {
  if (!id || tickCount === 0 || submittedSessions.has(id) || submittingSessions.has(id)) return;
  submittingSessions.add(id);
  pendingSaves++;
  saving.value = true;
  try {
    applyBoard(await submitSnakeReplay(id, tickCount, moveLog));
    submittedSessions.add(id);
    leaderboardError.value = "";
    saveError.value = "";
  } catch {
    saveError.value = "Результат не сохранён. Проверьте соединение.";
  } finally {
    submittingSessions.delete(id);
    pendingSaves--;
    saving.value = pendingSaves > 0;
  }
}

function persistCurrent() {
  if (score.value === 0 || !sessionId.value) return;
  void persist(sessionId.value, ticks.value, [...moves.value]);
}

async function restart() {
  const version = ++runVersion;
  persistCurrent();
  state.value = "starting";
  sessionId.value = null;
  saveError.value = "";
  try {
    const session = await startSnakeSession();
    if (version !== runVersion) return;
    sessionId.value = session.session_id;
    resetLocal(session.seed);
  } catch {
    if (version !== runVersion) return;
    sessionId.value = null;
    saveError.value = "Рейтинг недоступен: эта партия не сохранится.";
    resetLocal(randomSeed());
  }
}

function tick() {
  if (state.value !== "running" || !snake.value.length) return;
  if (pendingDirection.value !== direction.value) {
    direction.value = pendingDirection.value;
    moves.value.push({ tick: ticks.value, direction: direction.value });
  }
  const head = snake.value[0];
  const vector = vectors[direction.value];
  const next = { x: head.x + vector.x, y: head.y + vector.y };
  const outside = next.x < 0 || next.x >= COLUMNS || next.y < 0 || next.y >= ROWS;
  const collision = snake.value.some((point) => point.x === next.x && point.y === next.y);
  ticks.value++;
  if (outside || collision) {
    state.value = "over";
    persistCurrent();
    return;
  }
  snake.value.unshift(next);
  if (next.x === food.value.x && next.y === food.value.y) {
    score.value += POINTS_PER_FOOD;
    if (!placeFood()) {
      state.value = "over";
      persistCurrent();
    }
  } else {
    snake.value.pop();
  }
}

function turn(next: SnakeDirection) {
  if (state.value === "starting" || state.value === "over") return;
  const current = vectors[direction.value];
  const vector = vectors[next];
  if (current.x + vector.x === 0 && current.y + vector.y === 0) return;
  pendingDirection.value = next;
  if (state.value === "paused") state.value = "running";
}

function togglePause() {
  if (state.value === "over") {
    void restart();
    return;
  }
  if (state.value === "starting") return;
  state.value = state.value === "paused" ? "running" : "paused";
  accumulator = 0;
}

function onKeydown(event: KeyboardEvent) {
  const turns: Record<string, SnakeDirection> = {
    ArrowUp: "up",
    KeyW: "up",
    ArrowDown: "down",
    KeyS: "down",
    ArrowLeft: "left",
    KeyA: "left",
    ArrowRight: "right",
    KeyD: "right",
  };
  const next = turns[event.code];
  if (next) {
    event.preventDefault();
    turn(next);
    return;
  }
  if (event.code === "Space" && !(event.target instanceof HTMLElement && event.target.closest("button"))) {
    event.preventDefault();
    togglePause();
  }
}

function onVisibilityChange() {
  if (document.hidden && state.value === "running") state.value = "paused";
}

function onWindowBlur() {
  if (state.value === "running") state.value = "paused";
}

function roundedRect(
  context: CanvasRenderingContext2D,
  x: number,
  y: number,
  width: number,
  height: number,
  radius: number
) {
  context.beginPath();
  context.moveTo(x + radius, y);
  context.arcTo(x + width, y, x + width, y + height, radius);
  context.arcTo(x + width, y + height, x, y + height, radius);
  context.arcTo(x, y + height, x, y, radius);
  context.arcTo(x, y, x + width, y, radius);
  context.closePath();
}

function createBackground() {
  background = document.createElement("canvas");
  background.width = COLUMNS * CELL;
  background.height = ROWS * CELL;
  const context = background.getContext("2d");
  if (!context) return;
  context.fillStyle = "#07150f";
  context.fillRect(0, 0, background.width, background.height);
  for (let y = 0; y < ROWS; y++) {
    for (let x = 0; x < COLUMNS; x++) {
      context.fillStyle = (x + y) % 2 === 0 ? "#0a1b13" : "#0c1e15";
      context.fillRect(x * CELL, y * CELL, CELL, CELL);
    }
  }
  context.strokeStyle = "rgba(134, 239, 172, 0.035)";
  context.lineWidth = 1;
  for (let x = 0; x <= COLUMNS; x += 5) {
    context.beginPath();
    context.moveTo(x * CELL + 0.5, 0);
    context.lineTo(x * CELL + 0.5, background.height);
    context.stroke();
  }
  for (let y = 0; y <= ROWS; y += 5) {
    context.beginPath();
    context.moveTo(0, y * CELL + 0.5);
    context.lineTo(background.width, y * CELL + 0.5);
    context.stroke();
  }
}

function drawFood(context: CanvasRenderingContext2D, timestamp: number) {
  const centerX = food.value.x * CELL + CELL / 2;
  const centerY = food.value.y * CELL + CELL / 2 + 1;
  const pulse = reducedMotion.matches ? 1 : 1 + Math.sin(timestamp / 140) * 0.07;
  context.save();
  context.shadowColor = "rgba(248, 113, 113, 0.7)";
  context.shadowBlur = 14;
  context.fillStyle = "#fb7185";
  context.beginPath();
  context.arc(centerX, centerY, 5.1 * pulse, 0, Math.PI * 2);
  context.fill();
  context.shadowBlur = 0;
  context.strokeStyle = "#a16207";
  context.lineWidth = 1.4;
  context.beginPath();
  context.moveTo(centerX, centerY - 4);
  context.lineTo(centerX + 1, centerY - 7);
  context.stroke();
  context.fillStyle = "#4ade80";
  context.beginPath();
  context.ellipse(centerX + 3, centerY - 6, 2.6, 1.4, -0.45, 0, Math.PI * 2);
  context.fill();
  context.restore();
}

function drawSnake(context: CanvasRenderingContext2D) {
  for (let index = snake.value.length - 1; index >= 0; index--) {
    const segment = snake.value[index];
    const inset = index === 0 ? 1 : 1.5;
    const lightness = index === 0 ? 68 : Math.max(40, 56 - (index / snake.value.length) * 15);
    context.fillStyle = `hsl(${145 + Math.min(index, 20) * 0.4} 72% ${lightness}%)`;
    context.shadowColor = index === 0 ? "rgba(74, 222, 128, 0.55)" : "transparent";
    context.shadowBlur = index === 0 ? 12 : 0;
    roundedRect(context, segment.x * CELL + inset, segment.y * CELL + inset, CELL - inset * 2, CELL - inset * 2, 4);
    context.fill();
  }
  context.shadowBlur = 0;
  const head = snake.value[0];
  if (!head) return;
  const centerX = head.x * CELL + CELL / 2;
  const centerY = head.y * CELL + CELL / 2;
  const forward = vectors[direction.value];
  const perpendicular = { x: -forward.y, y: forward.x };
  for (const side of [-1, 1]) {
    const eyeX = centerX + forward.x * 3.4 + perpendicular.x * side * 3.1;
    const eyeY = centerY + forward.y * 3.4 + perpendicular.y * side * 3.1;
    context.fillStyle = "#f0fdf4";
    context.beginPath();
    context.arc(eyeX, eyeY, 1.9, 0, Math.PI * 2);
    context.fill();
    context.fillStyle = "#052e16";
    context.beginPath();
    context.arc(eyeX + forward.x * 0.7, eyeY + forward.y * 0.7, 0.9, 0, Math.PI * 2);
    context.fill();
  }
}

function draw(timestamp: number) {
  const context = canvas.value?.getContext("2d");
  if (!context) return;
  context.clearRect(0, 0, COLUMNS * CELL, ROWS * CELL);
  if (background) context.drawImage(background, 0, 0);
  drawFood(context, timestamp);
  drawSnake(context);
}

function loop(timestamp: number) {
  if (!previousTime) previousTime = timestamp;
  const elapsed = Math.min(timestamp - previousTime, 100);
  previousTime = timestamp;
  if (state.value === "running") {
    accumulator += elapsed;
    while (accumulator >= stepMs.value && state.value === "running") {
      accumulator -= stepMs.value;
      tick();
    }
  } else {
    accumulator = 0;
  }
  draw(timestamp);
  animationFrame = requestAnimationFrame(loop);
}

onMounted(() => {
  createBackground();
  document.addEventListener("visibilitychange", onVisibilityChange);
  window.addEventListener("blur", onWindowBlur);
  void loadLeaderboard();
  void restart();
  animationFrame = requestAnimationFrame(loop);
});

onBeforeUnmount(() => {
  runVersion++;
  persistCurrent();
  document.removeEventListener("visibilitychange", onVisibilityChange);
  window.removeEventListener("blur", onWindowBlur);
  if (animationFrame !== null) cancelAnimationFrame(animationFrame);
});
</script>

<template>
  <Transition name="app-modal" appear>
    <div class="modal-backdrop snake-backdrop">
      <section
        ref="dialog"
        class="snake-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="snake-title"
        @keydown="onKeydown"
      >
        <header class="snake-header">
          <div>
            <span class="snake-eyebrow">ARCADE · 70 × 40</span>
            <h2 id="snake-title">Змейка</h2>
          </div>
          <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="emit('close')">
            <X :size="18" />
          </button>
        </header>

        <div class="snake-layout">
          <main class="snake-main">
            <div class="snake-scorebar">
              <div class="snake-metric snake-metric-current">
                <span>Счёт</span>
                <strong>{{ score }}</strong>
              </div>
              <div class="snake-metric">
                <span>Рекорд</span>
                <strong>{{ displayedBest }}</strong>
              </div>
              <div class="snake-metric">
                <span>Скорость</span>
                <strong>{{ level }}</strong>
              </div>
              <span class="snake-state" :class="state"> <span></span>{{ statusLabel }} </span>
            </div>

            <div class="snake-board-shell">
              <div
                ref="board"
                class="snake-board"
                role="application"
                tabindex="0"
                autofocus
                :aria-label="`Игровое поле 70 на 40. ${statusLabel}. Счёт ${score}`"
                @pointerdown="board?.focus()"
              >
                <canvas ref="canvas" :width="COLUMNS * CELL" :height="ROWS * CELL">
                  Используйте стрелки или WASD для управления.
                </canvas>
                <div v-if="state !== 'running'" class="snake-board-overlay">
                  <template v-if="state === 'starting'">
                    <span class="snake-loader"></span>
                    <strong>Готовим поле</strong>
                  </template>
                  <template v-else-if="state === 'paused'">
                    <Pause :size="30" />
                    <strong>Пауза</strong>
                    <span>Нажмите пробел, чтобы продолжить</span>
                  </template>
                  <template v-else>
                    <strong>Игра окончена</strong>
                    <span class="snake-final-score">{{ score }} очков</span>
                    <span v-if="saving">Сохраняем результат…</span>
                    <button class="primary-button compact-action" type="button" @click="restart">Ещё раз</button>
                  </template>
                </div>
              </div>
            </div>

            <div class="snake-game-footer">
              <div class="snake-keyboard-hint">
                <Keyboard :size="18" />
                <span><strong>Стрелки / WASD</strong> — движение</span>
                <span><strong>Пробел</strong> — пауза</span>
              </div>
              <div class="snake-actions">
                <button
                  class="text-button compact-action"
                  type="button"
                  :disabled="state === 'starting'"
                  @click="togglePause"
                >
                  <RotateCcw v-if="state === 'over'" :size="15" />
                  <Play v-else-if="state === 'paused'" :size="15" />
                  <Pause v-else :size="15" />
                  {{ state === "over" ? "Ещё раз" : state === "paused" ? "Продолжить" : "Пауза" }}
                </button>
                <button class="text-button compact-action" type="button" @click="restart">
                  <RotateCcw :size="15" />Заново
                </button>
              </div>
            </div>

            <div class="snake-touch-controls" aria-label="Сенсорное управление">
              <button type="button" aria-label="Вверх" @click="turn('up')"><ArrowUp :size="22" /></button>
              <button type="button" aria-label="Влево" @click="turn('left')"><ArrowLeft :size="22" /></button>
              <button type="button" aria-label="Вниз" @click="turn('down')"><ArrowDown :size="22" /></button>
              <button type="button" aria-label="Вправо" @click="turn('right')"><ArrowRight :size="22" /></button>
            </div>
            <p v-if="saveError" class="snake-save-error" role="status">{{ saveError }}</p>
          </main>

          <aside class="snake-leaderboard">
            <div class="snake-leaderboard-head">
              <span class="snake-trophy"><Trophy :size="20" /></span>
              <div>
                <h3>Лидерборд</h3>
                <span>Лучшие результаты</span>
              </div>
            </div>

            <div class="snake-personal-best">
              <Crown :size="20" />
              <div>
                <span>Ваш рекорд</span>
                <strong>{{ displayedBest }}</strong>
              </div>
              <span class="snake-personal-rank">{{ rank ? `#${rank}` : "—" }}</span>
            </div>

            <div v-if="leaderboardLoading && !leaders.length" class="snake-leaderboard-message">Загружаем рейтинг…</div>
            <div v-else-if="leaderboardError && !leaders.length" class="snake-leaderboard-message">
              {{ leaderboardError }}
            </div>
            <div v-else-if="!leaders.length" class="snake-leaderboard-message">Здесь появится первый результат</div>
            <ol v-else class="snake-leaders">
              <li
                v-for="leader in leaders"
                :key="leader.user_id"
                :class="{ current: leader.user_id === currentUserID }"
              >
                <span class="snake-leader-rank" :class="{ podium: leader.rank <= 3 }">{{ leader.rank }}</span>
                <span class="snake-leader-name">{{ leader.username }}</span>
                <strong>{{ leader.score }}</strong>
              </li>
            </ol>
          </aside>
        </div>
      </section>
    </div>
  </Transition>
</template>
