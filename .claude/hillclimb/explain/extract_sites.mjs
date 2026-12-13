import fs from "node:fs";
import path from "node:path";

const root = process.argv[2];
const uiSrc = path.join(root, "src/http/ui/src");
const en = JSON.parse(fs.readFileSync(path.join(uiSrc, "i18n/en.json"), "utf8"));
const ru = JSON.parse(fs.readFileSync(path.join(uiSrc, "i18n/ru.json"), "utf8"));

const lookup = (obj, key) => key.split(".").reduce((o, k) => (o && typeof o === "object" ? o[k] : undefined), obj);

const walk = (dir, out = []) => {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) walk(p, out);
    else if (p.endsWith(".tsx")) out.push(p);
  }
  return out;
};

const tKey = (expr) => {
  if (!expr) return null;
  const m = expr.match(/^\{?\s*t\(\s*["'`]([^"'`]+)["'`]/);
  return m ? m[1] : null;
};

const attr = (tag, name) => {
  const re = new RegExp(`\\b${name}=`);
  const i = tag.search(re);
  if (i < 0) return null;
  let j = i + name.length + 1;
  if (tag[j] === '"') return tag.slice(j, tag.indexOf('"', j + 1) + 1);
  if (tag[j] !== "{") return null;
  let depth = 0;
  for (let k = j; k < tag.length; k++) {
    if (tag[k] === "{") depth++;
    else if (tag[k] === "}") {
      depth--;
      if (depth === 0) return tag.slice(j, k + 1);
    }
  }
  return null;
};

const sites = [];
for (const file of walk(uiSrc)) {
  const src = fs.readFileSync(file, "utf8");
  const re = /aiTopic="([^"]+)"/g;
  let m;
  while ((m = re.exec(src))) {
    const start = src.lastIndexOf("<", m.index);
    let end = src.indexOf("/>", m.index);
    const gt = src.indexOf(">\n", m.index);
    if (gt >= 0 && (end < 0 || gt < end)) end = gt;
    const tag = src.slice(start, end + 2);
    const comp = (tag.match(/^<([A-Za-z0-9.]+)/) || [])[1];
    const fields = {};
    for (const name of ["label", "helperText", "description", "info", "fieldDoc", "aiContext", "value", "checked"]) {
      const raw = attr(tag, name);
      if (!raw) continue;
      const key = tKey(raw);
      fields[name] = key
        ? { key, en: lookup(en, key) ?? null, ru: lookup(ru, key) ?? null }
        : { raw: raw.length > 160 ? raw.slice(0, 160) + "..." : raw };
    }
    sites.push({
      topic: m[1],
      file: path.relative(root, file),
      line: src.slice(0, m.index).split("\n").length,
      component: comp,
      fields,
    });
  }
}
process.stdout.write(JSON.stringify(sites, null, 1));
