import { readFileSync } from "node:fs";

const PLURAL = /_(zero|one|two|few|many|other)$/;
const REQUIRED_FORMS = { en: ["one", "other"], ru: ["one", "few", "many"], tr: ["one", "other"] };

const flatten = (node, prefix, out) => {
  for (const [key, value] of Object.entries(node)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (value !== null && typeof value === "object") flatten(value, path, out);
    else out.push(path);
  }
  return out;
};

const load = (file) => flatten(JSON.parse(readFileSync(file, "utf8")), "", []);

const pluralGroups = (keys) => {
  const all = new Set(keys);
  const forms = new Map();
  for (const key of keys) {
    const match = key.match(PLURAL);
    if (!match) continue;
    const base = key.slice(0, -match[0].length);
    if (!forms.has(base)) forms.set(base, new Set());
    forms.get(base).add(match[1]);
  }
  const groups = new Map();
  for (const [base, set] of forms) {
    const bare = all.has(base);
    if (set.size >= 2 || bare || set.has("one")) groups.set(base, { forms: set, bare });
  }
  return groups;
};

const [enFile, otherFile, other = "ru"] = process.argv.slice(2);
if (!enFile || !otherFile || !REQUIRED_FORMS[other]) {
  console.error("usage: node i18n-keys.mjs <en.json> <other.json> [ru|tr]");
  process.exit(2);
}

const normalized = (keys, groups) =>
  new Set(
    keys.map((key) => {
      const base = key.replace(PLURAL, "");
      return base !== key && groups.has(base) ? base : key;
    }),
  );

const locales = { en: load(enFile), [other]: load(otherFile) };
const groups = { en: pluralGroups(locales.en), [other]: pluralGroups(locales[other]) };
const enKeys = normalized(locales.en, groups.en);
const otherKeys = normalized(locales[other], groups[other]);
const problems = [];

for (const key of enKeys) if (!otherKeys.has(key)) problems.push(`missing in ${other}: ${key}`);
for (const key of otherKeys) if (!enKeys.has(key)) problems.push(`missing in en: ${key}`);

for (const lang of ["en", other]) {
  for (const [base, { forms, bare }] of groups[lang]) {
    const missing = REQUIRED_FORMS[lang].filter(
      (form) => !forms.has(form) && !(form === "other" && bare),
    );
    if (missing.length) problems.push(`${lang} plural ${base} lacks _${missing.join(", _")}`);
  }
}

for (const line of problems) console.log(line);
process.exit(problems.length ? 1 : 0);
