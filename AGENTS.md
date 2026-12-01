# Mivo (觅知) — Agent Instructions

Mivo is an enterprise AI knowledge workbench adapted from `Tencent/WeKnora` (`upstream` remote). Read `GLOSSARY.md` and relevant files in `docs/adr/` before planning or changing code.

## Agent skills

### Issue tracker

GitHub Issues in `jhr19930522/Mivo` via the `gh` CLI (always confirm `gh repo view --json nameWithOwner` resolves to `jhr19930522/Mivo` before filing issues). See `docs/agents/issue-tracker.md`.

### Triage labels

Default five canonical roles (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout: root `GLOSSARY.md` and `docs/adr/`. See `docs/agents/domain.md`.
