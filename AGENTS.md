# Project Instructions

- This project is in technical preview. Preserve existing databases across upgrades.
- Every database schema change must be added as a new, forward-only startup migration. Keep migrations ordered, never modify a migration that may already have run, and include any required data backfill in the same migration.

## Database portability

SQLite is the database Anchor runs on today. PostgreSQL is a long-term plan, so do not lock Anchor into SQLite:

- Keep SQL, drivers, and dialect checks inside `internal/db`. `main.go` only selects the dialect; the rest of the code only uses `Store` methods.
- Do not remove the PostgreSQL dialect. Every new query and migration must support both dialects. Prefer one portable query converted with `numberedPlaceholders`; write two versions only when the SQL really differs.
- Keep SQLite-only features, such as pragmas, isolated behind a dialect check, and do not make application behavior depend on them.
- PostgreSQL is not covered by tests yet. Say so when a change touches its code path.

## UI changes

- Before creating or modifying any UI, read `specs/STYLE.md` and follow it.
- Use the existing design tokens and shared components.
- Embed all web UI assets, including templates, stylesheets, scripts, images, and fonts, in the Go binary with `go:embed`. Read and serve them from an embedded filesystem; do not add runtime working-directory or filesystem dependencies for UI assets.
- Verify spacing, typography, colors, responsive behavior, and dark-theme compatibility before finishing UI work.
