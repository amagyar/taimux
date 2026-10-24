#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..");

function parseArgs(argv) {
  const out = {
    version: "",
    distDir: "",
    npmRoot: path.join(repoRoot, "npm"),
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "--version" && argv[i + 1]) {
      out.version = argv[++i].replace(/^v/, "");
    } else if (arg === "--dist" && argv[i + 1]) {
      out.distDir = path.resolve(argv[++i]);
    } else if (arg === "--npm-root" && argv[i + 1]) {
      out.npmRoot = path.resolve(argv[++i]);
    }
  }
  return out;
}

const TARGETS = [
  { pkgName: "@taimux/cli-darwin-arm64", dir: "cli-darwin-arm64", goos: "darwin", goarch: "arm64" },
  { pkgName: "@taimux/cli-darwin-x64", dir: "cli-darwin-x64", goos: "darwin", goarch: "amd64" },
  { pkgName: "@taimux/cli-linux-x64", dir: "cli-linux-x64", goos: "linux", goarch: "amd64" },
  { pkgName: "@taimux/cli-linux-arm64", dir: "cli-linux-arm64", goos: "linux", goarch: "arm64" },
];

function findBinaryInDist(distDir, goos, goarch) {
  if (!distDir || !fs.existsSync(distDir)) {
    return null;
  }
  const direct = path.join(distDir, `taimux-${goos}-${goarch}`);
  if (fs.existsSync(direct)) {
    return direct;
  }
  const entries = fs.readdirSync(distDir, { withFileTypes: true });
  for (const entry of entries) {
    if (!entry.isDirectory()) continue;
    if (entry.name.includes(`${goos}_${goarch}`)) {
      const candidate = path.join(distDir, entry.name, "taimux");
      if (fs.existsSync(candidate)) {
        return candidate;
      }
    }
  }
  return null;
}

const { version, distDir, npmRoot } = parseArgs(process.argv.slice(2));
if (!version) {
  console.error("Usage: node scripts/stage-npm.mjs --version <semver> [--dist <dist-dir>] [--npm-root <npm-dir>]");
  process.exit(1);
}

// 1. Update root npm/taimux/package.json
const rootPkgPath = path.join(npmRoot, "taimux", "package.json");
const rootPkg = JSON.parse(fs.readFileSync(rootPkgPath, "utf8"));
rootPkg.version = version;
if (rootPkg.optionalDependencies) {
  for (const t of TARGETS) {
    if (t.pkgName in rootPkg.optionalDependencies) {
      rootPkg.optionalDependencies[t.pkgName] = version;
    }
  }
}
fs.writeFileSync(rootPkgPath, JSON.stringify(rootPkg, null, 2) + "\n");

// 2. Update platform sub-packages and stage binaries if --dist is provided
for (const t of TARGETS) {
  const pkgDir = path.join(npmRoot, t.dir);
  const pkgJsonPath = path.join(pkgDir, "package.json");
  const pkg = JSON.parse(fs.readFileSync(pkgJsonPath, "utf8"));
  pkg.version = version;
  fs.writeFileSync(pkgJsonPath, JSON.stringify(pkg, null, 2) + "\n");

  if (distDir) {
    const srcBin = findBinaryInDist(distDir, t.goos, t.goarch);
    if (!srcBin) {
      console.error(`Missing compiled binary for ${t.goos}/${t.goarch} in ${distDir}`);
      process.exit(1);
    }
    const destBin = path.join(pkgDir, "bin", "taimux");
    fs.mkdirSync(path.dirname(destBin), { recursive: true });
    fs.copyFileSync(srcBin, destBin);
    fs.chmodSync(destBin, 0o755);
  }
}

console.log(`Staged npm packages at version ${version} in ${npmRoot}`);
