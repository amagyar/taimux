#!/usr/bin/env node
"use strict";

const { spawnSync } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const SUPPORTED_PLATFORMS = {
  "darwin-arm64": "@taimux/cli-darwin-arm64",
  "darwin-x64": "@taimux/cli-darwin-x64",
  "linux-x64": "@taimux/cli-linux-x64",
  "linux-arm64": "@taimux/cli-linux-arm64",
};

function resolveBinaryPath() {
  if (process.env.TAIMUX_BINARY_PATH && fs.existsSync(process.env.TAIMUX_BINARY_PATH)) {
    return process.env.TAIMUX_BINARY_PATH;
  }

  const key = `${process.platform}-${process.arch}`;
  const pkgName = SUPPORTED_PLATFORMS[key];
  if (!pkgName) {
    console.error(
      `Error: taimux does not have a prebuilt npm package for platform ${key} (expected one of: ${Object.keys(SUPPORTED_PLATFORMS).join(", ")}).`
    );
    process.exit(1);
  }

  try {
    const pkgJsonPath = require.resolve(`${pkgName}/package.json`);
    const candidate = path.join(path.dirname(pkgJsonPath), "bin", "taimux");
    if (fs.existsSync(candidate)) {
      return candidate;
    }
  } catch (_) {
    // Fall back to sibling directory layout in monorepo / staged workspace
  }

  const siblingCandidate = path.resolve(__dirname, "..", "..", `cli-${key}`, "bin", "taimux");
  if (fs.existsSync(siblingCandidate)) {
    return siblingCandidate;
  }

  console.error(
    `Error: Could not locate the taimux binary from optional dependency ${pkgName}. Make sure optional dependencies are not disabled (--no-optional).`
  );
  process.exit(1);
}

const binPath = resolveBinaryPath();
try {
  fs.chmodSync(binPath, 0o755);
} catch (_) {
  // Ignore on read-only filesystems
}

const result = spawnSync(binPath, process.argv.slice(2), {
  stdio: "inherit",
});

if (result.error) {
  console.error(`Error spawning taimux binary (${binPath}): ${result.error.message}`);
  process.exit(1);
}

if (result.signal) {
  process.kill(process.pid, result.signal);
}

process.exit(result.status ?? 1);
