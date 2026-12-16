<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { BookOpen, ChevronLeft, ChevronRight, Search } from "lucide-vue-next";
import { groups as wikiGroups, pages as wikiPages, type WikiPage } from "virtual:wiki";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";

const PAGE_QUERY_KEY = "page";
const PAGE_STORAGE_KEY = "epsgen-docs-page";

const pageBySlug = new Map(wikiPages.map((entry) => [entry.slug, entry]));

const navGroups = wikiGroups
  .map((group) => ({
    label: group.label,
    pages: group.slugs.map((slug) => pageBySlug.get(slug)).filter((entry): entry is WikiPage => Boolean(entry)),
  }))
  .filter((group) => group.pages.length > 0);

function readSlugFromUrl(): string | null {
  try {
    return new URLSearchParams(window.location.search).get(PAGE_QUERY_KEY);
  } catch {
    return null;
  }
}

function initialSlug(): string {
  const requested = readSlugFromUrl();
  if (requested && pageBySlug.has(requested)) return requested;
  try {
    const stored = window.localStorage.getItem(PAGE_STORAGE_KEY);
    if (stored && pageBySlug.has(stored)) return stored;
  } catch {}
  return wikiPages[0]?.slug || "";
}

const activeSlug = ref(initialSlug());
const activeHeading = ref("");
const query = ref("");
const contentRef = ref<HTMLElement | null>(null);

const page = computed(() => pageBySlug.get(activeSlug.value) || wikiPages[0]);
const flatPages = computed(() => navGroups.flatMap((group) => group.pages));
const currentIndex = computed(() => flatPages.value.findIndex((entry) => entry.slug === activeSlug.value));
const previousPage = computed(() => (currentIndex.value > 0 ? flatPages.value[currentIndex.value - 1] : null));
const nextPage = computed(() =>
  currentIndex.value >= 0 && currentIndex.value < flatPages.value.length - 1
    ? flatPages.value[currentIndex.value + 1]
    : null
);

const trimmedQuery = computed(() => query.value.trim().toLowerCase());
const searching = computed(() => trimmedQuery.value.length >= 2);

// Индекс собран на этапе сборки, поэтому поиск - это обычный проход по массиву
// страниц: заголовок, краткое описание и текст статьи.
const results = computed(() => {
  if (!searching.value) return [];
  const needle = trimmedQuery.value;
  return wikiPages
    .map((entry) => {
      const haystack = entry.text.toLowerCase();
      const inTitle = entry.title.toLowerCase().includes(needle);
      const position = haystack.indexOf(needle);
      if (!inTitle && position === -1) return null;
      const headings = entry.headings.filter((heading) => heading.text.toLowerCase().includes(needle)).slice(0, 4);
      const snippet =
        position === -1
          ? entry.summary
          : "…" + entry.text.slice(Math.max(0, position - 60), position + 120).trim() + "…";
      const score = (inTitle ? 0 : 1) + (headings.length > 0 ? 0 : 1);
      return { page: entry, snippet, headings, score };
    })
    .filter((entry): entry is NonNullable<typeof entry> => Boolean(entry))
    .sort((a, b) => a.score - b.score || a.page.order - b.page.order);
});

function syncUrl(slug: string, anchor = "") {
  try {
    const url = new URL(window.location.href);
    url.searchParams.set("view", "docs");
    url.searchParams.set(PAGE_QUERY_KEY, slug);
    url.hash = anchor;
    window.history.replaceState(null, "", `${url.pathname}${url.search}${url.hash}`);
  } catch {}
  try {
    window.localStorage.setItem(PAGE_STORAGE_KEY, slug);
  } catch {}
}

function scrollToAnchor(anchor: string) {
  if (!anchor) {
    window.scrollTo({ top: 0, behavior: "auto" });
    return;
  }
  let id = anchor;
  try {
    id = decodeURIComponent(anchor);
  } catch {}
  const target = document.getElementById(id);
  if (!target) return;
  const top = target.getBoundingClientRect().top + window.scrollY - 76;
  window.scrollTo({ top, behavior: "smooth" });
  activeHeading.value = anchor;
}

async function openPage(slug: string, anchor = "") {
  if (!pageBySlug.has(slug)) return;
  activeSlug.value = slug;
  syncUrl(slug, anchor ? "#" + anchor : "");
  await nextTick();
  if (anchor) scrollToAnchor(anchor);
  else window.scrollTo({ top: 0, behavior: "auto" });
}

function isPlainClick(event: MouseEvent) {
  return event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;
}

function onNavClick(event: MouseEvent, slug: string, anchor = "") {
  if (!isPlainClick(event)) return;
  event.preventDefault();
  openPage(slug, anchor);
}

// Ссылки внутри статьи ведут либо на другую страницу вики, либо на якорь этой
// же страницы: обе формы обрабатываем сами, чтобы не перезагружать приложение.
function onContentClick(event: MouseEvent) {
  if (!isPlainClick(event)) return;
  const link = (event.target as HTMLElement | null)?.closest("a");
  if (!link) return;
  const slug = link.getAttribute("data-wiki-page");
  if (slug && pageBySlug.has(slug)) {
    event.preventDefault();
    const anchor = link.getAttribute("href")?.split("#")[1] || "";
    openPage(slug, anchor);
    return;
  }
  const href = link.getAttribute("href") || "";
  if (href.startsWith("#")) {
    event.preventDefault();
    syncUrl(activeSlug.value, href);
    scrollToAnchor(href.slice(1));
  }
}

// Кнопку копирования вешаем на готовый HTML: он приходит из сборки, поэтому
// проще один раз обойти блоки кода, чем перекладывать их в компоненты.
function decorateCodeBlocks() {
  const root = contentRef.value;
  if (!root) return;
  root.querySelectorAll<HTMLElement>("pre").forEach((block) => {
    if (block.parentElement?.classList.contains("docs-code")) return;
    const wrapper = document.createElement("div");
    wrapper.className = "docs-code";
    block.parentElement?.insertBefore(wrapper, block);
    wrapper.appendChild(block);
    if (!navigator.clipboard) return;
    const button = document.createElement("button");
    button.type = "button";
    button.className = "docs-copy";
    button.textContent = "Копировать";
    button.addEventListener("click", async () => {
      const code = block.querySelector("code");
      try {
        await navigator.clipboard.writeText((code?.textContent || "").replace(/\n$/, ""));
        button.textContent = "Скопировано";
        button.classList.add("done");
      } catch {
        button.textContent = "Не удалось";
      }
      window.setTimeout(() => {
        button.textContent = "Копировать";
        button.classList.remove("done");
      }, 1600);
    });
    wrapper.appendChild(button);
  });
}

let observer: IntersectionObserver | null = null;

function observeHeadings() {
  observer?.disconnect();
  const root = contentRef.value;
  if (!root || typeof IntersectionObserver === "undefined") return;
  const targets = root.querySelectorAll<HTMLElement>("h2[id], h3[id]");
  if (targets.length === 0) return;
  observer = new IntersectionObserver(
    (entries) => {
      const visible = entries
        .filter((entry) => entry.isIntersecting)
        .sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)[0];
      if (visible?.target.id) activeHeading.value = visible.target.id;
    },
    { rootMargin: "-80px 0px -70% 0px", threshold: 0 }
  );
  targets.forEach((target) => observer?.observe(target));
}

async function refreshContent() {
  await nextTick();
  decorateCodeBlocks();
  observeHeadings();
}

useContextRefresh(refreshContent);

onMounted(async () => {
  const anchor = window.location.hash.slice(1);
  syncUrl(activeSlug.value, window.location.hash);
  await refreshContent();
  if (anchor) scrollToAnchor(anchor);
});

onBeforeUnmount(() => {
  observer?.disconnect();
});

watch(activeSlug, () => {
  activeHeading.value = "";
  refreshContent();
});
</script>

<template>
  <section class="docs-layout">
    <aside class="docs-nav table-panel">
      <div class="docs-search">
        <Search :size="15" />
        <input v-model="query" placeholder="Поиск по документации" type="search" />
      </div>

      <div v-if="searching" class="docs-nav-body">
        <div class="docs-results-count">
          {{ results.length === 0 ? "Ничего не найдено" : `Найдено страниц: ${results.length}` }}
        </div>
        <button
          v-for="result in results"
          :key="result.page.slug"
          class="docs-result"
          type="button"
          @click="openPage(result.page.slug)"
        >
          <strong>{{ result.page.title }}</strong>
          <span class="docs-result-group">{{ result.page.group }}</span>
          <span class="docs-result-snippet">{{ result.snippet }}</span>
          <span v-if="result.headings.length" class="docs-result-headings">
            <span v-for="heading in result.headings" :key="heading.id">{{ heading.text }}</span>
          </span>
        </button>
      </div>

      <div v-else class="docs-nav-body">
        <div v-for="group in navGroups" :key="group.label" class="docs-nav-group">
          <span class="docs-nav-group-label">{{ group.label }}</span>
          <a
            v-for="entry in group.pages"
            :key="entry.slug"
            class="docs-nav-item"
            :class="{ active: entry.slug === activeSlug }"
            :href="`?view=docs&page=${entry.slug}`"
            @click="onNavClick($event, entry.slug)"
          >
            {{ entry.title }}
          </a>
        </div>
      </div>
    </aside>

    <article class="docs-article">
      <header class="docs-article-head">
        <span class="docs-article-group">
          <BookOpen :size="14" />
          {{ page?.group }}
        </span>
        <h1>{{ page?.title }}</h1>
        <p v-if="page?.summary" class="docs-article-summary">{{ page.summary }}</p>
      </header>

      <div ref="contentRef" class="docs-content" @click="onContentClick" v-html="page?.html"></div>

      <nav class="docs-pager">
        <a
          v-if="previousPage"
          class="docs-pager-link"
          :href="`?view=docs&page=${previousPage.slug}`"
          @click="onNavClick($event, previousPage.slug)"
        >
          <ChevronLeft :size="15" />
          <span>
            <span class="docs-pager-label">Назад</span>
            <strong>{{ previousPage.title }}</strong>
          </span>
        </a>
        <span v-else></span>
        <a
          v-if="nextPage"
          class="docs-pager-link next"
          :href="`?view=docs&page=${nextPage.slug}`"
          @click="onNavClick($event, nextPage.slug)"
        >
          <span>
            <span class="docs-pager-label">Дальше</span>
            <strong>{{ nextPage.title }}</strong>
          </span>
          <ChevronRight :size="15" />
        </a>
      </nav>
    </article>

    <aside v-if="page && page.headings.length > 1" class="docs-toc">
      <span class="docs-toc-label">На этой странице</span>
      <a
        v-for="heading in page.headings"
        :key="heading.id"
        class="docs-toc-item"
        :class="{ active: heading.id === activeHeading, nested: heading.level === 3 }"
        :href="`#${heading.id}`"
        @click.prevent="openPage(activeSlug, heading.id)"
      >
        {{ heading.text }}
      </a>
    </aside>
  </section>
</template>
