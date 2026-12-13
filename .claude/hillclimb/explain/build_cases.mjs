import fs from "node:fs";
import path from "node:path";

const repo = process.argv[2];
const sitesPath = process.argv[3];
const here = path.dirname(new URL(import.meta.url).pathname);
const ui = path.join(repo, "src/http/ui/src");
const locales = {
  en: JSON.parse(fs.readFileSync(path.join(ui, "i18n/en.json"), "utf8")),
  ru: JSON.parse(fs.readFileSync(path.join(ui, "i18n/ru.json"), "utf8")),
};
const facts = JSON.parse(fs.readFileSync(path.join(repo, "src/ai/topics.json"), "utf8"));
const sites = JSON.parse(fs.readFileSync(sitesPath, "utf8"));
const spec = JSON.parse(fs.readFileSync(path.join(here, "cases.spec.json"), "utf8"));

const NS = {
  dns: "sets.dns", routing: "sets.routing", targets: "sets.targets",
  "fragmentation.combo": "sets.tcp.splitting.combo", "fragmentation.disorder": "sets.tcp.splitting.disorder",
  fragmentation: "sets.tcp.splitting", "faking.sni_mutation": "sets.faking.mutation", faking: "sets.faking.fakeSni",
  "tcp.desync": "sets.faking.desync", "tcp.incoming": "sets.faking.incoming", "tcp.win": "sets.faking.window",
  tcp: "sets.tcp.general", mss_clamp: "sets.tcp.general", udp: "sets.udp", escalate: "sets.escalation",
  "system.ai": "settings.Ai", "system.dns": "settings.Dns", "system.ip_health": "settings.IPHealth",
  "system.tables": "settings.Feature", "system.web_server.mcp": "settings.Mcp",
};

const lookup = (lang, key) => key.split(".").reduce((o, k) => (o && typeof o === "object" ? o[k] : undefined), locales[lang]);

const labelKeyForPath = (p) => {
  const segs = p.split(".");
  for (let n = Math.min(3, segs.length - 1); n >= 1; n--) {
    const ns = NS[segs.slice(0, n).join(".")];
    if (ns === undefined) continue;
    const raw = segs.slice(n).join("_").replace(/_(sec)$/, "");
    const field = raw.replace(/_([a-z0-9])/g, (_m, c) => c.toUpperCase());
    const key = `${ns}.${field}`;
    return lookup("en", key) !== undefined ? key : undefined;
  }
  return undefined;
};

const text = (lang, key, interp) => {
  const v = lookup(lang, key);
  if (typeof v !== "string") throw new Error(`missing ${lang} string ${key}`);
  return v.replace(/\{\{\s*(\w+)\s*\}\}/g, (_m, k) => (interp && k in interp ? interp[k] : `{{${k}}}`));
};

const out = [];
for (const c of spec) {
  const site = sites.find((s) => s.topic === c.topic);
  if (!site) throw new Error(`no UI call site for ${c.topic}`);
  const f = site.fields;
  const siteLabel = f.label?.key ?? labelKeyForPath(c.topic);
  const siteDoc = (f.description ?? f.helperText ?? f.fieldDoc)?.key;
  const siteInfo = c.doc_override?.info ?? f.info?.key;
  let labelKey = c.label;
  if (c.from_site || c.label_from_site) labelKey = siteLabel ?? c.label;
  let docKeys = c.doc ?? [];
  if (c.from_site) docKeys = [siteDoc, siteInfo].filter(Boolean);
  if (c.info_from_site && siteInfo) docKeys = [...docKeys, siteInfo];
  if (!labelKey) throw new Error(`no label for ${c.id}`);
  const lang = c.lang;
  const value = typeof c.value === "object" ? c.value[lang] : c.value;
  const req = {
    topic: c.topic,
    field_label: text(lang, labelKey, c.interp),
    field_doc: docKeys.map((k) => text(lang, k, c.interp)).join(" ").trim(),
    value,
    context_json: c.context ? JSON.stringify(c.context) : "",
    question: "",
    language: lang,
  };
  const section = c.topic.split(".")[0];
  out.push({
    prompt_id: c.id,
    tags: [section, lang, c.value_kind, facts[c.topic] ? "facts" : "no-facts", req.field_doc ? "doc" : "no-doc"],
    request: req,
    meta: { label_key: labelKey, doc_keys: docKeys, site: `${site.file}:${site.line}`, facts_chars: (facts[c.topic] ?? "").length },
  });
}
fs.writeFileSync(path.join(here, "cases.json"), JSON.stringify(out, null, 1) + "\n");

const fence = (s) => {
  const longest = Math.max(2, ...[...s.matchAll(/`+/g)].map((m) => m[0].length));
  return "`".repeat(longest + 1);
};
const md = [
  "# Settings explainer eval: inputs",
  "",
  `${out.length} cases. Each is the body the 'Ask AI' button POSTs to /api/ai/explain; b4 adds the topics.json facts server-side.`,
  "",
  "| id | tags | label | value | context | facts chars | UI call site |",
  "| --- | --- | --- | --- | --- | --- | --- |",
  ...out.map((r) => `| ${r.prompt_id} | ${r.tags.join(", ")} | ${r.request.field_label.replace(/\|/g, "/")} | ${r.request.value || "-"} | ${r.request.context_json ? "yes" : "-"} | ${r.meta.facts_chars || "-"} | ${r.meta.site} |`),
  "",
];
for (const r of out) {
  const body = JSON.stringify(r.request, null, 2);
  const fz = fence(body);
  md.push(`## ${r.prompt_id}`, "", `${fz}json`, body, fz, "");
}
fs.writeFileSync(path.join(here, "cases.md"), md.join("\n"));

const by = (i) => out.reduce((a, r) => ((a[r.tags[i]] = (a[r.tags[i]] ?? 0) + 1), a), {});
console.log(JSON.stringify({ n: out.length, section: by(0), lang: by(1), value: by(2), facts: by(3), doc: by(4) }));
const docLens = out.map((r) => r.request.field_doc.length).sort((a, b) => a - b);
console.log("field_doc chars min/median/max", docLens[0], docLens[Math.floor(docLens.length / 2)], docLens.at(-1));
