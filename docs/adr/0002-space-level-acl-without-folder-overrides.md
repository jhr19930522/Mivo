# Enforce ACLs Strictly at the Space and Role Level

Access control in Mivo is evaluated exclusively at the **Space + Role** boundary; **Folder**s and **Tag**s provide navigation and filtering only and cannot override permissions, and each **Document** belongs to exactly one **Space**. This keeps chunk-level pre-filtering in retrieval queries deterministic and fast without complex per-node ACL inheritance trees. Note that the **Contributor** **Role**'s rule limiting edit/delete actions to a **Member**'s own uploaded **Document**s is a fixed mutation ownership check rather than a per-document ACL override; read access and retrieval pre-filtering remain strictly **Space**-scoped.

## Considered Options

- **Per-folder / per-document ACL overrides**: Rejected because overriding permissions at arbitrary tree depths complicates vector chunk metadata synchronization and forces expensive recursive permission checks during search.
- **Multi-space document mounting (symlinks)**: Rejected to prevent ambiguous ownership and conflicting retention/tagging policies across spaces; cross-space sharing uses explicit copy or publish instead.
