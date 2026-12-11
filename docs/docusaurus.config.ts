import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { themes as prismThemes } from "prism-react-renderer";
import type { Config, LoadContext, Plugin } from "@docusaurus/types";
import type * as Preset from "@docusaurus/preset-classic";

type LatestRelease = { version: string; date: string } | null;

function latestReleasePlugin(context: LoadContext): Plugin {
  const changelog = join(context.siteDir, "..", "changelog.md");
  return {
    name: "b4-latest-release",
    getPathsToWatch: () => [changelog],
    async loadContent(): Promise<LatestRelease> {
      const text = await readFile(changelog, "utf8");
      const match = text.match(/^## \[(\d+\.\d+\.\d+)\] - (\d{4}-\d{2}-\d{2})/m);
      return match ? { version: match[1], date: match[2] } : null;
    },
    async contentLoaded({ content, actions }) {
      actions.setGlobalData(content);
    },
  };
}

type SidebarItem = {
  type: string;
  id?: string;
  label?: string;
  items?: SidebarItem[];
  link?: { type: string; id?: string };
};

type DocsContent = {
  loadedVersions: {
    docs: { id: string; title: string; description: string; permalink: string }[];
    sidebars: Record<string, SidebarItem[]>;
  }[];
};

function llmsTxtPlugin(context: LoadContext): Plugin {
  let text = "";
  return {
    name: "b4-llms-txt",
    async allContentLoaded({ allContent }) {
      const [version] = (allContent["docusaurus-plugin-content-docs"].default as DocsContent).loadedVersions;
      const docs = new Map(version.docs.map((doc) => [doc.id, doc]));
      const entry = (id?: string) => {
        const doc = id ? docs.get(id) : undefined;
        if (!doc) return [];
        const description = doc.description ? `: ${doc.description}` : "";
        return [`- [${doc.title}](${context.siteConfig.url}${doc.permalink})${description}`];
      };
      const entries = (items: SidebarItem[]): string[] =>
        items.flatMap((item) =>
          item.type === "category"
            ? [...(item.link?.type === "doc" ? entry(item.link.id) : []), ...entries(item.items ?? [])]
            : entry(item.id),
        );
      const sections = Object.values(version.sidebars)
        .flat()
        .flatMap((item) => (item.type === "category" ? [`## ${item.label}`, "", ...entries([item]), ""] : []));
      const summary = context.codeTranslations["home.meta.description"] ?? context.siteConfig.tagline;
      text = [`# ${context.siteConfig.title}`, "", `> ${summary}`, "", ...sections].join("\n");
    },
    async postBuild({ outDir }) {
      await writeFile(join(outDir, "llms.txt"), text);
    },
  };
}

const config: Config = {
  title: "B4 - Bye Bye Big Bro",
  tagline: "Censorship bypass and traffic routing for Linux and routers",
  favicon: "img/favicon.ico",
  url: "https://docs.b4core.app",
  baseUrl: "/",

  onBrokenLinks: "throw",
  onBrokenAnchors: "throw",

  markdown: {
    mermaid: true,
  },
  themes: [
    "@docusaurus/theme-mermaid",
    [
      "@easyops-cn/docusaurus-search-local",
      {
        hashed: true,
        language: ["en", "ru"],
        indexBlog: false,
        docsRouteBasePath: "/docs",
        highlightSearchTermsOnTargetPage: true,
      },
    ],
  ],

  plugins: [
    latestReleasePlugin,
    llmsTxtPlugin,
    [
      "@docusaurus/plugin-client-redirects",
      {
        redirects: [{ from: "/docs/advanced", to: "/docs/reference" }],
      },
    ],
  ],

  i18n: {
    defaultLocale: "en",
    locales: ["en", "ru"],
    localeConfigs: {
      en: { label: "English" },
      ru: { label: "Русский" },
    },
  },

  presets: [
    [
      "classic",
      {
        docs: {
          sidebarPath: "./sidebars.ts",
          editUrl: "https://github.com/DanielLavrushin/b4/tree/main/docs/",
        },
        theme: {
          customCss: "./src/css/custom.css",
        },
      } satisfies Preset.Options,
    ],
  ],

  themeConfig: {
    navbar: {
      title: "",
      logo: {
        alt: "B4 Logo",
        src: "img/favicon.svg",
      },
      items: [
        {
          type: "docSidebar",
          sidebarId: "tutorialSidebar",
          position: "left",
          label: "Docs",
        },
        {
          to: "/swagger",
          label: "API",
          position: "left",
        },
        {
          to: "/docs/changelog",
          label: "Changelog",
          position: "left",
        },
        {
          type: "localeDropdown",
          position: "right",
        },
        {
          href: "https://github.com/DanielLavrushin/b4",
          label: "GitHub",
          position: "right",
        },
      ],
    },
    footer: {
      style: "dark",
      copyright: `Copyright © ${new Date().getFullYear()} B4 Project`,
    },
    prism: {
      theme: prismThemes.dracula,
      darkTheme: prismThemes.dracula,
    },
  } satisfies Preset.ThemeConfig,
};

export default config;
