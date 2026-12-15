# Keep the Source Bank Anonymous With Two Lines of Defense

**Bank Basis** collected from client banks is a reusable asset, but no bank or other user may learn which **Source Bank** it came from. Anonymity is therefore enforced structurally rather than by prompting: (1) at import, person-name and contact columns are dropped and detected bank names, abbreviations, and bank-branded product names are replaced with 某银行 after the importer reviews every hit; (2) at output, a deterministic denylist filter over all registered bank names and aliases rewrites agent answers, tool results (including `data_analysis` rows), and exports. The real bank name is a protected **Space** attribute visible only to that **Space**'s **Space Admin**s and **System Admin**s, Space display names use project codes, and the tool layer strips the real name before anything reaches a language model, so the model cannot leak what it never sees. Answers call the single in-scope bank 本行 and any other bank 某银行; when several appear in one answer they become 某银行A/B, with aliases valid only within that answer so repeated questions cannot be correlated.

## Considered Options

- **Prompt-only instruction to avoid bank names**: Rejected. A single model slip discloses a client, and basis text itself embeds bank names, product brands, and staff names.
- **Stable per-bank aliases (银行A always means the same bank)**: Rejected. Stable aliases let a reader re-identify a bank by accumulating answers.
- **Strip internal system names too**: Rejected by default. Names such as core banking, trade-finance, or bill systems are what makes a basis reusable. The importer may mark individually distinctive system names for replacement.

## Consequences

- The MVP serves only the internal team, but these rules are designed for the case where bank or regulator users later log in, so opening access needs no rework.
