import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import MarkdownIt from "markdown-it";
import type { Plugin } from "vite";

const VIRTUAL_ID = "virtual:wiki";
const RESOLVED_ID = "\0virtual:wiki";

const WIKI_DIR = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../docs/wiki");

interface Heading {
  id: string;
  text: string;
  level: number;
}

interface Page {
  slug: string;
  title: string;
  group: string;
  order: number;
  summary: string;
  html: string;
  text: string;
  headings: Heading[];
}

function parseFrontMatter(source: string): { data: Record<string, string>; body: string } {
  const match = /^---\r?\n([\s\S]*?)\r?\n---\r?\n?/.exec(source);
  if (!match) return { data: {}, body: source };
  const data: Record<string, string> = {};
  for (const line of match[1].split(/\r?\n/)) {
    const separator = line.indexOf(":");
    if (separator === -1) continue;
    const key = line.slice(0, separator).trim();
    const value = line
      .slice(separator + 1)
      .trim()
      .replace(/^["']|["']$/g, "");
    if (key) data[key] = value;
  }
  return { data, body: source.slice(match[0].length) };
}

function slugify(value: string): string {
  return value
    .toLowerCase()
    .replace(/[`*_~]/g, "")
    .replace(/[^\p{L}\p{N}\s-]/gu, "")
    .trim()
    .replace(/\s+/g, "-");
}

function plainText(html: string): string {
  return html
    .replace(/<pre[\s\S]*?<\/pre>/g, (block) => block.replace(/<[^>]+>/g, " "))
    .replace(/<[^>]+>/g, " ")
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&amp;/g, "&")
    .replace(/\s+/g, " ")
    .trim();
}

function createRenderer(headings: Heading[], slugs: Map<string, number>) {
  const md = new MarkdownIt({ html: false, linkify: true, typographer: false, breaks: false });

  md.renderer.rules.heading_open = (tokens, index, options, _env, self) => {
    const token = tokens[index];
    const level = Number(token.tag.slice(1));
    const text = tokens[index + 1]?.content || "";
    const base = slugify(text) || `section-${index}`;
    const seen = slugs.get(base) || 0;
    slugs.set(base, seen + 1);
    const id = seen === 0 ? base : `${base}-${seen}`;
    token.attrSet("id", id);
    if (level === 2 || level === 3) headings.push({ id, text, level });
    return self.renderToken(tokens, index, options);
  };

  md.renderer.rules.table_open = () => '<div class="docs-table"><table>';
  md.renderer.rules.table_close = () => "</table></div>";

  const defaultLink =
    md.renderer.rules.link_open || ((tokens, index, options, _env, self) => self.renderToken(tokens, index, options));
  md.renderer.rules.link_open = (tokens, index, options, env, self) => {
    const token = tokens[index];
    const href = token.attrGet("href") || "";
    const internal = /^([\w.-]+)\.md(#.*)?$/.exec(href);
    if (internal) {
      const slug = internal[1];
      const anchor = internal[2] || "";
      token.attrSet("href", `?view=docs&page=${slug}${anchor}`);
      token.attrSet("data-wiki-page", slug);
    } else if (/^https?:\/\//.test(href)) {
      token.attrSet("target", "_blank");
      token.attrSet("rel", "noreferrer noopener");
    }
    return defaultLink(tokens, index, options, env, self);
  };

  return md;
}

function readPages(): Page[] {
  if (!fs.existsSync(WIKI_DIR)) return [];
  const pages: Page[] = [];
  for (const file of fs.readdirSync(WIKI_DIR).sort()) {
    if (!file.endsWith(".md")) continue;
    const source = fs.readFileSync(path.join(WIKI_DIR, file), "utf8");
    const { data, body } = parseFrontMatter(source);
    const headings: Heading[] = [];
    const md = createRenderer(headings, new Map());
    const html = md.render(body);
    const slug = file.replace(/\.md$/, "");
    pages.push({
      slug,
      title: data.title || slug,
      group: data.group || "Документация",
      order: Number(data.order || "1000"),
      summary: data.summary || "",
      html,
      text: plainText(html),
      headings,
    });
  }
  return pages.sort((a, b) => a.order - b.order || a.title.localeCompare(b.title, "ru"));
}

export function wiki(): Plugin {
  return {
    name: "epsgen-wiki",
    resolveId(id) {
      if (id === VIRTUAL_ID) return RESOLVED_ID;
      return null;
    },
    load(id) {
      if (id !== RESOLVED_ID) return null;
      const pages = readPages();
      const groups: Array<{ label: string; slugs: string[] }> = [];
      for (const page of pages) {
        const group = groups.find((entry) => entry.label === page.group);
        if (group) group.slugs.push(page.slug);
        else groups.push({ label: page.group, slugs: [page.slug] });
      }
      return `export const pages = ${JSON.stringify(pages)};\nexport const groups = ${JSON.stringify(groups)};\n`;
    },
    configureServer(server) {
      server.watcher.add(WIKI_DIR);
      const reload = (file: string) => {
        if (!file.endsWith(".md")) return;
        if (!path.resolve(file).startsWith(WIKI_DIR)) return;
        const module = server.moduleGraph.getModuleById(RESOLVED_ID);
        if (module) server.moduleGraph.invalidateModule(module);
        server.ws.send({ type: "full-reload" });
      };
      server.watcher.on("add", reload);
      server.watcher.on("change", reload);
      server.watcher.on("unlink", reload);
    },
  };
}
