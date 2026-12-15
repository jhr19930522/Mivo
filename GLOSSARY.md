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
A private **Space** owned by a single **Member** and editable/readable only by that **Member**; it is never shared to a **Team** or exposed via an **API Key**.
_Avoid_: Private library, personal drive

**Team**:
The single collaboration and sharing boundary in Mivo (backed by `organizations` and `kb_shares`): a **Member** keeps personal **Space**s private by default and shares chosen **Space**s into a **Team** with *Viewer* or *Editor* permission, where effective access is `min(share permission, team role)`. Joining a **Team** grants access to all **Space**s shared with that **Team** across both the workbench and the **Member**'s personal **API Key** / MCP without switching workspaces.
_Avoid_: Workspace switcher, tenant switching, per-space member ACL duplication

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
A credential issued to a **Member** authorizing read-only external retrieval (REST & MCP) across the **Member**'s non-**Personal Vault** **Space**s that are either shared with any **Team** the **Member** belongs to or have **External API Exposure** explicitly enabled—without switching workspaces; duplicate **Document**s across multiple **Space**s in the same retrieval scope count their weight only once.
_Avoid_: Token, secret

## Regulatory Compliance

**Regulation Mode**:
An opt-in **Space**-level policy (disabled by default, toggled by a **Space Admin**) that treats the **Space**'s **Document**s as regulations: structure-aware **Clause** chunking, **Effectiveness Status** filtering, and external-model enrichment, backfilling existing **Document**s when turned on.
_Avoid_: Compliance space, legal mode

**Clause**:
A unit of a regulation **Document** located by its structural path (part, chapter, section, article, paragraph, item, sub-item, or attachment), whose identity stays stable across re-parsing; one **Clause** may span several **Chunk**s and one **Chunk** may hold several short **Clause**s.
_Avoid_: Article chunk, provision slice

**Effectiveness Status**:
The legal validity of a regulation **Document**: *Effective*, *Partially Amended*, *Repealed*, or *Not Yet Effective*; *Repealed* and *Not Yet Effective* **Document**s are excluded from retrieval by default, while **Document**s without a status are always retrievable.
_Avoid_: Status, validity flag, parse status

**Supersede Candidate**:
A suspected pairing in which a newly added regulation **Document** is a new version of an older **Document** in the same **Space**, raised for a **Member** to decide whether the older one becomes *Repealed* or *Partially Amended*; an exact re-upload is a duplicate, not a **Supersede Candidate**.
_Avoid_: Duplicate, conflict, version clash

**Clause Relation**:
A directed link from one **Clause** to another **Clause** or to an external regulation, typed as *references*, *amends*, *repeals*, *supplements*, or *exception to*.
_Avoid_: Graph edge, link, citation

**Citation Correction**:
A **Member**'s judgment on an answer citation that marks the cited **Clause** as wrongly retrieved and optionally binds the correct **Clause**, becoming training evidence for the shared retrieval models.
_Avoid_: Feedback, rating, thumbs-down

**Golden Dataset**:
A **System Admin**-curated set of queries with expected **Clause**s, including deliberately confusable trap queries, used only locally to gate whether new retrieval model weights may go live.
_Avoid_: Test set, benchmark, eval set

**Labeling Model**:
The high-throughput, low-cost external language model a **Space** uses for bulk enrichment such as metadata extraction, **Tag**ging, and **Clause** interpretation.
_Avoid_: Cheap model, fast model

**Reasoning Model**:
The flagship external language model that answers questions, resolves conflicts between **Clause**s, and writes cited reports.
_Avoid_: Strong model, chat model

**Teacher Model**:
The company-wide external language model, configured by a **System Admin**, that synthesizes training queries for the shared retrieval models.
_Avoid_: Generator model, synthetic model

## Regulatory Reporting

**Reporting System**:
A family of regulatory submissions governed by one regulator's filing rules and released in numbered regulation versions, such as EAST, One-Table (一表通), 1104, Financial Base Data (金融基础数据), or PBOC Statistics Centralization (人行大集中).
_Avoid_: Report type, regulator, channel

**Reporting Table**:
One table of a **Reporting System** that groups a set of **Reporting Item**s, such as the EAST 对公信贷分户账 or the PBOC A1411 balance sheet report; it has its own lifecycle across **Reporting Period**s.
_Avoid_: Report, form, 报文, sheet

**Reporting Item**:
The smallest unit a **Reporting System** requires a bank to submit, such as an EAST field or a 1104 report line; an aggregate line may be defined as a formula over other **Reporting Item**s.
_Avoid_: Field, indicator, metric, column

**Item Correspondence**:
A link between **Reporting Item**s of two different **Reporting System**s, such as a One-Table item and its EAST counterpart, marked as identical or differing, and bound to the regulation versions on both sides.
_Avoid_: Mapping, 映射规则, cross reference

**Reporting Basis**:
The statement of what a **Reporting Table** and its **Reporting Item**s report and how they are produced, taking one of two forms: **Standard Basis** or **Bank Basis**.
_Avoid_: Spec, field definition, 指标口径

**Standard Basis**:
The regulator's definition of a **Reporting Table**'s collection scope and of each **Reporting Item**'s meaning, format, code values, and filling rules, kept once per regulation version, shared by all banks, and grounded in **Clause**s.
_Avoid_: Official definition, template basis, 银监口径

**Bank Basis**:
One bank's way of producing one **Reporting Table**, composed of one or more **Basis Segment**s and versioned as a whole over a range of **Reporting Period**s.
_Avoid_: Local basis, custom basis, bank override

**Basis Segment**:
One business line or data-source slice of a **Bank Basis**, such as corporate loans or bill discounting, with its own source systems, collection scope, and filters; the rows of a **Reporting Table** are the union of its **Basis Segment**s.
_Avoid_: 业务口径N, 加工段, part, section

**Item Mapping**:
How one **Basis Segment** fills one **Reporting Item**, with a business facet (source system, screen, screen field, business rule) and a technical facet (mapping method, expression, source data fields), plus how far the bank's data currently satisfies it.
_Avoid_: Field mapping rule, lineage, Item Correspondence

**Source Bank**:
The bank from which a **Bank Basis** was collected, whose identity is confidential: only **Space Admin**s of the owning **Space** and **System Admin**s see it, and everywhere else it appears as 本行 (the bank in the current scope) or 某银行 (any other bank).
_Avoid_: Client, customer, origin bank

**Format Profile**:
A confirmed extraction plan that describes how one family of basis spreadsheets lays out **Reporting Table**s, **Standard Basis**, **Basis Segment**s, and **Item Mapping**s, reused and adjusted for later imports.
_Avoid_: Template, parser, importer

**Reporting Period**:
The date a submission's data refers to (for example a month-end or quarter-end), which selects the **Bank Basis** versions, **Standard Basis** regulation versions, and regulation **Document**s effective at that time.
_Avoid_: As-of date, batch date, data date

**Regulatory Assistant**:
The single built-in agent of the workbench, bound to a fixed, read-only tool set for regulatory work that **Member**s cannot alter.
_Avoid_: Copilot, smart reasoning agent, bot
