# Ship a Single Read-Only Regulatory Assistant With a Server-Locked Tool Set

The upstream WeKnora agent engine is re-enabled as exactly one built-in **Regulatory Assistant**. Its tool set is defined only by code and configuration: search and read **Document**s with **Effectiveness Status** enforced on reads and **Clause Relation** expansion, `search_reporting_items`, `get_reporting_basis`, `data_analysis`, `rule_calc`, and `ask_user`. The server rejects any API attempt to change that tool set, and the agent management UI and the other upstream built-in agents stay hidden. Web, shell/sandbox, memory, external MCP, browser, and all write tools are excluded. This matters because today Mivo gates agents only in the frontend: `updateBuiltinAgent` overwrites `allowed_tools` wholesale, and agent routes are always registered. `data_analysis` sends the model only the schema, row count, aggregates, and at most 20 sample rows, and the full result is shown only to the user. The MVP processes only desensitized or test data, and handling real detailed bank data waits for a separate on-premises decision.

## Considered Options

- **Re-enable the upstream agent UI and let Admins compose agents**: Rejected. One admin edit could attach shell or web tools to a regulatory agent, and frontend-only gating is no boundary.
- **Allow the agent to draft basis edits behind human confirmation in the MVP**: Deferred. The HITL wrapper exists, but writes are out of MVP scope.
- **Rely on prompt instructions to limit rows sent to the model**: Rejected. Truncation is enforced in the tool layer.
