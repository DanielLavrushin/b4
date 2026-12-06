import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { join } from "node:path";

const here = import.meta.dirname;
const root = join(here, "..", "..");
const out = join(here, "out");
const { version } = JSON.parse(readFileSync(join(here, "package.json"), "utf8"));
const SOURCE = [
  "package.json",
  "pnpm-workspace.yaml",
  "pnpm-lock.yaml",
  "src/http/ui/package.json",
  "hub/ui/package.json",
  "shared/design",
  "extensions/browser",
];

const zipName = (kind) => join(out, `b4-companion-${version}-${kind}.zip`);

const heading = `## [${version}] - `;
if (!readFileSync(join(here, "CHANGELOG.md"), "utf8").split("\n").some((line) => line.startsWith(heading))) {
  console.error(`CHANGELOG.md has no "${heading}YYYY-MM-DD" heading: rename [Unreleased] to it before packaging ${version}`);
  process.exit(1);
}

rmSync(out, { recursive: true, force: true });
mkdirSync(out);
for (const [kind, dir] of [
  ["chromium", "dist"],
  ["firefox", "dist-firefox"],
]) {
  execFileSync("zip", ["-qrX", zipName(kind), "."], { cwd: join(here, dir), stdio: "inherit" });
}
const listed = execFileSync("git", ["ls-files", "-co", "--exclude-standard", "--deduplicate", "--", ...SOURCE], {
  cwd: root,
  encoding: "utf8",
});
const files = listed.split("\n").filter((file) => file && existsSync(join(root, file)));
execFileSync("zip", ["-qX", zipName("source"), "-@"], { cwd: root, input: files.join("\n"), stdio: ["pipe", "inherit", "inherit"] });
for (const kind of ["chromium", "firefox", "source"]) console.log(zipName(kind));
