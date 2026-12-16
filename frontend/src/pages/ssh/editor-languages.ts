import type { Extension } from "@codemirror/state";
import type { StreamParser } from "@codemirror/language";

type Loader = () => Promise<Extension>;

function legacy(load: () => Promise<StreamParser<unknown>>): Loader {
  return async () => {
    const [{ StreamLanguage }, parser] = await Promise.all([import("@codemirror/language"), load()]);
    return StreamLanguage.define(parser);
  };
}

const json: Loader = async () => (await import("@codemirror/lang-json")).json();
const python: Loader = async () => (await import("@codemirror/lang-python")).python();
const shell = legacy(async () => (await import("@codemirror/legacy-modes/mode/shell")).shell);
const yaml = legacy(async () => (await import("@codemirror/legacy-modes/mode/yaml")).yaml);
const toml = legacy(async () => (await import("@codemirror/legacy-modes/mode/toml")).toml);
const properties = legacy(async () => (await import("@codemirror/legacy-modes/mode/properties")).properties);
const nginx = legacy(async () => (await import("@codemirror/legacy-modes/mode/nginx")).nginx);
const xml = legacy(async () => (await import("@codemirror/legacy-modes/mode/xml")).xml);
const html = legacy(async () => (await import("@codemirror/legacy-modes/mode/xml")).html);
const dockerfile = legacy(async () => (await import("@codemirror/legacy-modes/mode/dockerfile")).dockerFile);
const javascript = legacy(async () => (await import("@codemirror/legacy-modes/mode/javascript")).javascript);
const typescript = legacy(async () => (await import("@codemirror/legacy-modes/mode/javascript")).typescript);
const sql = legacy(async () => (await import("@codemirror/legacy-modes/mode/sql")).standardSQL);
const lua = legacy(async () => (await import("@codemirror/legacy-modes/mode/lua")).lua);
const go = legacy(async () => (await import("@codemirror/legacy-modes/mode/go")).go);
const ruby = legacy(async () => (await import("@codemirror/legacy-modes/mode/ruby")).ruby);
const perl = legacy(async () => (await import("@codemirror/legacy-modes/mode/perl")).perl);
const diff = legacy(async () => (await import("@codemirror/legacy-modes/mode/diff")).diff);
const cmake = legacy(async () => (await import("@codemirror/legacy-modes/mode/cmake")).cmake);

const byExtension: Record<string, [string, Loader]> = {
  json: ["JSON", json],
  py: ["Python", python],
  sh: ["Shell", shell],
  bash: ["Shell", shell],
  zsh: ["Shell", shell],
  yml: ["YAML", yaml],
  yaml: ["YAML", yaml],
  toml: ["TOML", toml],
  ini: ["INI", properties],
  cfg: ["INI", properties],
  cnf: ["INI", properties],
  conf: ["INI", properties],
  env: ["INI", properties],
  properties: ["INI", properties],
  service: ["INI", properties],
  timer: ["INI", properties],
  xml: ["XML", xml],
  svg: ["XML", xml],
  html: ["HTML", html],
  htm: ["HTML", html],
  js: ["JavaScript", javascript],
  mjs: ["JavaScript", javascript],
  ts: ["TypeScript", typescript],
  sql: ["SQL", sql],
  lua: ["Lua", lua],
  go: ["Go", go],
  rb: ["Ruby", ruby],
  pl: ["Perl", perl],
  diff: ["Diff", diff],
  patch: ["Diff", diff],
  cmake: ["CMake", cmake],
};

const byName: Record<string, [string, Loader]> = {
  dockerfile: ["Dockerfile", dockerfile],
  "cmakelists.txt": ["CMake", cmake],
  ".bashrc": ["Shell", shell],
  ".bash_profile": ["Shell", shell],
  ".profile": ["Shell", shell],
  ".zshrc": ["Shell", shell],
  ".env": ["INI", properties],
  crontab: ["Shell", shell],
};

export type EditorLanguage = { label: string; extension: Extension | null };

export async function languageFor(remotePath: string, content: string): Promise<EditorLanguage> {
  const name = (remotePath.split("/").pop() || "").toLowerCase();
  const extension = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1) : "";

  let match = byName[name] || byExtension[extension];
  if (!match && (name.startsWith("dockerfile") || name.endsWith(".dockerfile"))) match = byName.dockerfile;
  if ((!match || match[0] === "INI") && /(^|\/)nginx(\/|\.conf$)/.test(remotePath.toLowerCase())) {
    match = ["nginx", nginx];
  }
  if (!match) {
    const shebang = content.slice(0, 80).split("\n", 1)[0];
    if (/^#!.*\b(ba|z|da)?sh\b/.test(shebang)) match = ["Shell", shell];
    else if (/^#!.*python/.test(shebang)) match = ["Python", python];
  }
  if (!match) return { label: "Текст", extension: null };
  try {
    return { label: match[0], extension: await match[1]() };
  } catch {
    return { label: "Текст", extension: null };
  }
}
