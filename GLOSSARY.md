# Mivo (觅知)

Enterprise multi-tenant knowledge workbench for fast document discovery, online reading, and permission-filtered semantic retrieval.

## Language

**Space**:
The top-level isolation and access-control boundary that owns a set of **Document**s, taking one of three forms: **Public Plaza**, **Department/Project Space**, or **Personal Vault**.
_Avoid_: Dataset, knowledge base, workspace, tenant

**Public Plaza**:
A company-wide **Space** where every authenticated **Member** holds the default *Contributor* **Role**, enabling company-wide reading, downloading, and self-managed contributions.
_Avoid_: Global space, public repo

**Department/Project Space**:
A shared **Space** scoped to an organizational unit or project, governed by **Role** assignments.
_Avoid_: Team space, shared drive

**Personal Vault**:
A private **Space** owned by a single **Member** and inaccessible to anyone else unless explicitly copied out.
_Avoid_: Private library, personal drive

**Member**:
An authenticated user of Mivo who holds **Role**s across one or more **Space**s.
_Avoid_: User, account

**Role**:
A named permission level assigned to a **Member** within a **Space**: **Space Admin** (manage space settings, members, and all **Document**s), *Editor* (read, download, upload, edit, and delete any **Document**), *Contributor* (read, download, upload, and edit/delete only their own uploaded **Document**s), or *Viewer* (read and download only).
_Avoid_: Group, policy

**Folder**:
A hierarchical classification node inside a **Space** used purely to organize **Document**s; it never overrides the **Space**'s **Role** permissions.
_Avoid_: Directory ACL, sub-space

**Document**:
A single uploaded file and its extracted content, uniquely owned by one **Space** and placed optionally inside a **Folder**.
_Avoid_: File, collection, item

**Chunk**:
An indexed text segment derived from a **Document**, tagged with its owning **Space** so retrieval always enforces access boundaries before ranking.
_Avoid_: Slice, segment, embedding record

**Tag**:
A structured label attached to a **Document** (either manually or by **AI Auto-Tagging**) for cross-folder filtering and discovery.
_Avoid_: Category, keyword

**Tag Dictionary**:
A company-wide controlled vocabulary of standard **Tag**s maintained by a **System Admin** to keep **AI Auto-Tagging** consistent across **Space**s.
_Avoid_: Taxonomy, label preset

**AI Auto-Tagging**:
An opt-in **Space**-level policy that assigns **Tag**s from the **Tag Dictionary** using an external language model; disabled by default, backfills all existing **Document**s in the **Space** when turned on, and merges with manual **Tag**s without overwriting them.
_Avoid_: Smart tagging, auto-classification

**System Admin**:
A privileged **Member** who manages global platform settings, including external model credentials and the **Tag Dictionary**.
_Avoid_: Superuser, root

**Space Admin**:
A **Member** whose **Role** grants management control over a specific **Space**, including member **Role**s and toggling **AI Auto-Tagging** and **External API Exposure**.
_Avoid_: Owner-only, workspace manager

**External API Exposure**:
An opt-in **Space**-level switch (disabled by default) controlling whether a **Public Plaza** or **Department/Project Space** may be queried by external tools; **Personal Vault**s are always excluded.
_Avoid_: Public toggle, API flag

**API Key**:
A credential issued to a **Member** authorizing external tools to retrieve content strictly within the intersection of the **Member**'s readable **Space**s, **Space**s with **External API Exposure** enabled, and non-**Personal Vault** **Space**s.
_Avoid_: Token, secret
