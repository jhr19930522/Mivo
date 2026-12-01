# Convert Word/PPT to Cached PDF for Unified PDF.js Preview Instead of kkFileView

We will omit `kkFileView` and instead convert uploaded Word and PowerPoint documents asynchronously into cached PDFs on the backend so the frontend renders PDF, Word, and PPT through a single `PDF.js` drawer viewer, while rendering Excel spreadsheets with a lightweight read-only frontend table component. This saves ~2.5 GB of dedicated Java/LibreOffice heap memory and ensures Word/PPT documents support the same search-hit highlight anchoring as native PDFs.

## Considered Options

- **Containerized kkFileView**: Rejected because its iframe-based Office preview cannot support Mivo's yellow search-hit highlight anchoring redline and consumes significant baseline RAM on a 32 GB target host.
