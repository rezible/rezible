// Checks migrations against the migration policy.
//
//   recreatable  Every database can be recreated from 0001_init.sql: the migration directory must hold exactly that
//                one SQL file. The base is not consulted.
//   frozen       A database must be kept: merged migration files may not be edited or deleted; new ones may be
//                added. --allow-edits (a pull request labelled migration-fix) lifts the restriction. Compares the
//                merge base of --base and HEAD with the working tree; untracked files can only be additions.
//
// Usage: bun scripts/check-migrations.ts --base <ref> --policy recreatable|frozen [--allow-edits]

import { lstatSync, readdirSync } from "node:fs";
import { parseArgs } from "node:util";

const migrationsDir = "packages/apps/backend/internal/postgres/migrations";
const initMigration = "0001_init.sql";

const { values } = parseArgs({
  options: {
    base: { type: "string" },
    policy: { type: "string" },
    "allow-edits": { type: "boolean", default: false },
  },
});

const git = (...args: string[]) => {
  const result = Bun.spawnSync(["git", ...args]);
  if (result.exitCode !== 0) throw new Error(`git ${args.join(" ")}: ${result.stderr.toString().trim()}`);
  return result.stdout.toString();
};

const fail = (lines: string[]): never => {
  console.error(lines.join("\n"));
  process.exit(1);
};

const policy = values.policy;
if (policy !== "recreatable" && policy !== "frozen") fail([`--policy must be "recreatable" or "frozen", got "${policy}"`]);

if (policy === "recreatable") {
  const sqlFiles = readdirSync(migrationsDir).filter((name) => name.endsWith(".sql")).sort();
  const isRegularFile = sqlFiles.length === 1 && lstatSync(`${migrationsDir}/${sqlFiles[0]}`).isFile();
  if (sqlFiles.length !== 1 || sqlFiles[0] !== initMigration || !isRegularFile) {
    fail([
      `Migration policy is recreatable: ${migrationsDir} must hold exactly ${initMigration}, as a regular file.`,
      `  Found: ${sqlFiles.length > 0 ? sqlFiles.join(", ") : "no SQL files"}${sqlFiles.length === 1 && !isRegularFile ? " (not a regular file)" : ""}`,
      "Regenerate it with `just backend::regenerate-init-migration` instead.",
    ]);
  }
} else {
  const base = values.base ?? "";
  if (base === "" || /^0+$/.test(base)) {
    console.log("No base commit to compare with; migration check skipped.");
    process.exit(0);
  }

  // NUL-delimited: `git diff -z --name-status` emits status and path as alternating fields.
  const fields = git("diff", "-z", "--name-status", "--no-renames", git("merge-base", base, "HEAD").trim(), "--", migrationsDir)
    .split("\0")
    .filter(Boolean);
  const problems: string[] = [];
  for (let i = 0; i + 1 < fields.length; i += 2) {
    const [status, path] = [fields[i][0], fields[i + 1]];
    if (path.endsWith(".sql") && status !== "A") problems.push(`${path} ${status === "D" ? "deleted" : "edited"}`);
  }
  if (problems.length > 0 && !values["allow-edits"]) {
    fail([
      "Migration policy is frozen: merged migrations may not be edited or deleted.",
      ...problems.map((problem) => `  ${problem}`),
      "Add a new migration instead. A fix to a migration that failed in production needs the migration-fix label.",
    ]);
  }
  if (problems.length > 0) console.log(`Merged migrations edited, allowed by migration-fix:\n  ${problems.join("\n  ")}`);
}

console.log(`Migrations follow the ${policy} policy.`);
