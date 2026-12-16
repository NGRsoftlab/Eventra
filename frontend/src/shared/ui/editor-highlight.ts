import { HighlightStyle, syntaxHighlighting } from "@codemirror/language";
import type { Extension } from "@codemirror/state";
import { tags } from "@lezer/highlight";

// basicSetup registers defaultHighlightStyle as a fallback, so any style added
// here replaces it outright. Colours come from CSS variables to follow the theme
// switch without rebuilding the editor.
const style = HighlightStyle.define([
  {
    tag: [tags.comment, tags.lineComment, tags.blockComment, tags.docComment],
    color: "var(--syntax-comment)",
    fontStyle: "italic",
  },
  {
    tag: [tags.keyword, tags.controlKeyword, tags.definitionKeyword, tags.moduleKeyword, tags.self],
    color: "var(--syntax-keyword)",
  },
  { tag: [tags.string, tags.special(tags.string), tags.regexp], color: "var(--syntax-string)" },
  { tag: [tags.escape, tags.character], color: "var(--syntax-escape)" },
  { tag: [tags.number, tags.integer, tags.float, tags.bool, tags.null, tags.atom], color: "var(--syntax-number)" },
  {
    tag: [tags.function(tags.variableName), tags.function(tags.propertyName), tags.macroName],
    color: "var(--syntax-function)",
  },
  { tag: [tags.definition(tags.variableName), tags.definition(tags.propertyName)], color: "var(--syntax-definition)" },
  { tag: [tags.className, tags.typeName, tags.namespace, tags.annotation], color: "var(--syntax-type)" },
  { tag: [tags.propertyName, tags.attributeName], color: "var(--syntax-property)" },
  { tag: [tags.variableName, tags.name], color: "var(--syntax-variable)" },
  { tag: [tags.operator, tags.operatorKeyword, tags.derefOperator], color: "var(--syntax-operator)" },
  {
    tag: [tags.punctuation, tags.separator, tags.bracket, tags.paren, tags.brace, tags.squareBracket],
    color: "var(--syntax-punctuation)",
  },
  { tag: [tags.meta, tags.processingInstruction], color: "var(--syntax-meta)" },
  { tag: [tags.link, tags.url], color: "var(--syntax-function)", textDecoration: "underline" },
  { tag: tags.heading, color: "var(--syntax-type)", fontWeight: "700" },
  { tag: tags.emphasis, fontStyle: "italic" },
  { tag: tags.strong, fontWeight: "700" },
  { tag: tags.strikethrough, textDecoration: "line-through" },
  { tag: tags.invalid, color: "var(--syntax-invalid)" },
]);

export const editorHighlighting: Extension = syntaxHighlighting(style);
