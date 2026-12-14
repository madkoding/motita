#!/usr/bin/env node
// Can the release job's Node run the release tooling?
//
//   node scripts/check-release-node.mjs [workflow] [lockfile]
//
// Exit codes:
//   0  every package in the lockfile accepts the Node the release job sets up
//   1  one does not (the caller must fail): each one is named, with what it asks for
//   2  the check could not run (the workflow names no Node major, or a file is unreadable)
//
// Why this exists: Dependabot moved semantic-release to a major that refuses Node older
// than 26.13 while .github/workflows/release.yml still set up Node 22. The release job
// failed on every push to main for two weeks and nothing said so where a merge is decided:
// merged work never reached releases/latest, so `/update` and install.sh offered nothing.
// This runs on every pull request, so the bump that breaks the release is the one that fails.
//
// The workflow names a MAJOR ("node-version: 26"), and setup-node installs the newest
// release of it, so the job's Node is taken as the highest release of that major.
import { readFileSync } from "node:fs";

const workflow = process.argv[2] ?? ".github/workflows/release.yml";
const lockfile = process.argv[3] ?? "package-lock.json";

// The version a range is tested with: the newest release of the major the workflow names.
export function jobNode(text) {
  const m = text.match(/node-version:\s*['"]?(\d+)['"]?\s*$/m);
  return m ? [Number(m[1]), Infinity, Infinity] : null;
}

function parse(v) {
  const parts = v.replace(/^v/, "").split(".");
  return [0, 1, 2].map((i) => (parts[i] === undefined || /^[x*]$/i.test(parts[i]) ? 0 : Number(parts[i])));
}

function compare(a, b) {
  for (let i = 0; i < 3; i++) {
    if (a[i] !== b[i]) return a[i] < b[i] ? -1 : 1;
  }
  return 0;
}

// satisfies reads the ranges package.json files put under engines.node: comparators joined by
// spaces (all must hold) and alternatives joined by ||. Caret and tilde are read as npm does.
// A comparator it does not know is counted as met: the check is there to catch a floor, and a
// false alarm would teach people to ignore it.
export function satisfies(version, range) {
  return range.split("||").some((alt) => {
    const comps = alt.trim().replace(/(>=|<=|>|<|=|\^|~)\s+/g, "$1").split(/\s+/).filter(Boolean);
    return comps.every((c) => {
      const m = c.match(/^(>=|<=|>|<|=|\^|~)?v?(\d+(?:\.(?:\d+|[x*]))*)$/i);
      if (!m) return true;
      const [, op = "=", raw] = m;
      const want = parse(raw);
      const cmp = compare(version, want);
      switch (op) {
        case ">=": return cmp >= 0;
        case ">": return cmp > 0;
        case "<=": return cmp <= 0;
        case "<": return cmp < 0;
        case "^": return cmp >= 0 && version[0] === want[0];
        case "~": return cmp >= 0 && version[0] === want[0] && version[1] === want[1];
        default: {
          // A bare version: "26" or "26.x" is the whole major, "26.13" that minor.
          const given = raw.split(".").filter((p) => /^\d+$/.test(p)).length;
          return want.slice(0, given).every((n, i) => version[i] === n);
        }
      }
    });
  });
}

// refusals lists the packages of a lockfile whose engines.node the version does not meet.
export function refusals(version, lock) {
  const out = [];
  for (const [path, pkg] of Object.entries(lock.packages ?? {})) {
    const range = pkg?.engines?.node;
    if (path && typeof range === "string" && !satisfies(version, range)) {
      out.push(`${path.replace(/^.*node_modules\//, "")}@${pkg.version} needs Node ${range}`);
    }
  }
  return out;
}

function main() {
  let text, lock;
  try {
    text = readFileSync(workflow, "utf8");
    lock = JSON.parse(readFileSync(lockfile, "utf8"));
  } catch (err) {
    console.error(`could not check the release job's Node: ${err.message}`);
    return 2;
  }
  const version = jobNode(text);
  if (!version) {
    console.error(`could not check the release job's Node: ${workflow} names no node-version major`);
    return 2;
  }
  const bad = refusals(version, lock);
  if (bad.length) {
    console.error(`::error::the release job sets up Node ${version[0]}, and the release tooling refuses it:`);
    for (const b of bad) console.error(`  ${b}`);
    console.error(`Raise node-version in ${workflow}, or keep the package at a major that accepts it.`);
    return 1;
  }
  console.log(`the release job's Node ${version[0]} runs every package of ${lockfile}`);
  return 0;
}

if (import.meta.url === `file://${process.argv[1]}`) process.exit(main());
