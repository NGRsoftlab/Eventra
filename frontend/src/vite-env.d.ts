/// <reference types="vite/client" />

declare module "virtual:wiki" {
  export interface WikiHeading {
    id: string;
    text: string;
    level: number;
  }

  export interface WikiPage {
    slug: string;
    title: string;
    group: string;
    order: number;
    summary: string;
    html: string;
    text: string;
    headings: WikiHeading[];
  }

  export const pages: WikiPage[];
  export const groups: Array<{ label: string; slugs: string[] }>;
}
