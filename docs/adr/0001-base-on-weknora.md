# Base Mivo on Tencent/WeKnora Instead of Headless FastGPT

We will build **Mivo (觅知)** by adapting and extending `Tencent/WeKnora` (MIT license) rather than wrapping headless FastGPT with a custom aggregation gateway and Vue 3 frontend. WeKnora already provides a Vue 3 + Go + Python docreader + PostgreSQL/ParadeDB + Redis stack with multi-workspace isolation and citation jump-back, avoiding FastGPT's MongoDB dependency, dataset-only permission granularity, and commercial/branding license restrictions.

## Considered Options

- **Headless FastGPT + custom Vue 3 + aggregation gateway**: Rejected because FastGPT's Apache 2.0 license carries commercial/logo-removal restrictions, adds MongoDB alongside PostgreSQL, and lacks native three-tier space ACLs and view-only vs downloadable file controls.
- **Greenfield `mivo-core` from scratch**: Rejected to avoid reinventing workspace/document/chunk lifecycle plumbing that WeKnora already implements under MIT.
