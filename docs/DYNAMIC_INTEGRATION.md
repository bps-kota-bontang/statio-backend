# Dynamic table integration

New admin-only route: `POST /api/v1/integrations/import-dynamic`.
The existing `/integrations/import` and `/integrations/export` routes are unchanged.

The frontend Integration Import page uses this new route and displays per-table
verification, errors, and skipped-cell counts. Integration Configuration provides
separate masked inputs for the dynamic and legacy website cookies. Uploads accept
ZIP files up to 32 MiB; partial failure is not displayed as overall success.

Send multipart form field `file` containing the Statio export ZIP:

```text
metadata.json
files/<exported table>.xls
```

Metadata uses the existing export schema (`id`, `subjectId`, `year`, `file`).
The BPS table ID is `id.split("--")[0]`; `subjectId` is not used by the new importer.

## Configuration

- `INTEGRATION_DYNAMIC_WEBSITE_BASE_URL`: defaults to `https://web-be.apps.bps.go.id`.
- Configuration key `integration_dynamic_website_cookie`: authenticated cookie header
  for the new BPS site. Set through the existing configuration API, separately from
  the legacy `integration_website_cookie`. Never commit or log cookie values.
- Bun and the existing dependencies in `scripts/package.json` are required.
  The application Docker image includes the XLS reader.

## Processing

1. Read the matrix from XLS, excluding two header rows and the first label column.
   One worksheet per table/year is required. Matrix exports for zero, one, or two
   dimensions are supported; flat exports for three or more dimensions are rejected
   explicitly rather than mapped incorrectly.
2. Read `/tabel-dinamis/create/{tableID}`. Parse year choices, cell identities, and
   CSRF metadata from HTML. A year is mapped by its displayed label, never guessed.
3. If the year is available, submit Create. Otherwise read `/tabel-dinamis` and
   follow a matching Update link for the table. If the listing omits that link,
   inspect `/tabel-dinamis/update/{tableID}` directly. Read the year options from
   the page, then open `/tabel-dinamis/update/{tableID}/{yearID}`.
   If the year is not exposed by either page, the table fails with an explicit
   discovery error. No undocumented year endpoint or arithmetic year-ID mapping
   is assumed.
4. Map by original data-row/data-column position, not labels. Send the intersection
   of file and BPS dimensions. Report positions outside BPS bounds. Skip blank
   cells without compacting coordinates; numeric zero is sent. All-blank rows are
   omitted but subsequent row numbers retain their original positions.
5. POST JSON to `/tabel-dinamis/create` or `/tabel-dinamis/update`. Create includes
   the metadata envelope and `status: new`; Update uses `id_data` and `status: edit`.
   Session cookies are maintained across requests. CSRF uses the current
   `csrf_cookie_name` cookie when available, otherwise HTML `data-csrf`.
6. Read the Update page again and compare only submitted cells. A successful HTTP
   status or empty POST response alone does not count as success.
   Verification accepts BPS comma-separated thousands with optional dot decimals
   (for example `3,799,480` equals `3799480`) using exact numeric comparison.
   Malformed grouping and decimal commas are not stripped or guessed.

Files and tables are processed sequentially. There is no cross-table transaction
or automatic retry. A POST/verification failure may mean changes were already
saved: inspect BPS before retrying. Blank source cells do not request deletion of
existing BPS values. Correct positional alignment remains the caller's
responsibility; insertions in the middle cannot be inferred from different labels.

## Response

HTTP 200 means processing completed, not that every table succeeded. Inspect
`data.success`, `data.failed`, and each `data.results` entry:

- `item`: original export metadata.
- `operation`, `year_id`: chosen operation and discovered BPS year ID.
- `sent_cells`: cells included in an attempted POST, not proof of persistence.
- `skipped_empty`, `skipped_outside`: omitted source positions.
- `verified`: true only after successful read-back comparison.
- `error`: validation, discovery, submission, or verification error.

An invalid ZIP, empty metadata, or missing integration configuration returns HTTP
400. Unauthorized callers receive HTTP 403. Per-table errors do not stop other
tables. Duplicate table/year entries or ZIP paths are rejected.

Validation uses mock HTTP servers; live BPS access requires the operator's network
and a valid session. Do not copy production cookies or CSRF tokens into fixtures.
