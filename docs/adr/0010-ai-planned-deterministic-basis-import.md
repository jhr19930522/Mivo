# Import Basis Spreadsheets via AI-Planned, Deterministic Extraction

Client basis spreadsheets differ from bank to bank. Wide EAST and One-Table sheets place 5-column **Basis Segment** blocks side by side, Financial Base Data sheets carry join/filter rules and mapping expressions, and PBOC reports list indicators with measures and dimension filters. Mivo therefore does not hard-code importers per format. The program first reads each sheet's headers, merged cells, and up to ~30 sample rows, after local de-identification (ADR-0009). An external language model turns that into an extraction plan: sheet roles, header rows, segment column blocks, and the column-to-attribute mapping. Code then executes the plan deterministically, a **Member** reviews the preview (segments and items detected, unmatched columns), and the result lands as a draft **Bank Basis** version. Confirmed plans persist as **Format Profile**s, which are reused and adjusted for later imports.

## Considered Options

- **Fixed importers per known layout**: Rejected. Every new client layout would need code, and the user explicitly requires that formats not be frozen.
- **Let the model read and transcribe every cell**: Rejected. It is non-reproducible, unauditable, and expensive, and it would send whole basis documents off-premises instead of structure plus samples.

## Consequences

- Export is the opposite: it renders the canonical model into fixed styles modeled on the user's samples, starting with the EAST/One-Table wide layout. Every export passes through the ADR-0009 anonymity filter.
