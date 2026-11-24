set shell := ["bash", "-euc"]

# The migration policy CI enforces: "recreatable" while every database can be recreated from 0001_init.sql,
# "frozen" once a database must be kept.
migration_policy := "recreatable"

[doc("Prepare a fresh checkout for the tests: default configuration, generated ports and roles, dependencies")]
[working-directory("..")]
@prepare:
    [[ -f .env ]] || cp .env.example .env
    bun --no-env-file devenv/scripts/workspace-env.ts
    just backend::install
    bun install --frozen-lockfile

[doc("Check migrations against the migration policy; the frozen policy compares with BASE")]
[working-directory("..")]
[arg("allow_edits", long="allow-edits")]
[arg("policy", long="policy")]
@check-migrations BASE allow_edits="false" policy=migration_policy:
    bun --no-env-file devenv/scripts/check-migrations.ts --base '{{ BASE }}' --policy '{{ policy }}' \
      {{ if allow_edits == "true" { "--allow-edits" } else { "" } }}
