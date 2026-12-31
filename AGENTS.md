# Project Instructions

- This project is in technical preview. Preserve existing databases across upgrades.
- Every database schema change must be added as a new, forward-only startup migration. Keep migrations ordered, never modify a migration that may already have run, and include any required data backfill in the same migration.

## UI changes

- Before creating or modifying any UI, read `specs/STYLE.md` and follow it.
- Use the existing design tokens and shared components.
- Embed all web UI assets, including templates, stylesheets, scripts, images, and fonts, in the Go binary with `go:embed`. Read and serve them from an embedded filesystem; do not add runtime working-directory or filesystem dependencies for UI assets.
- Verify spacing, typography, colors, responsive behavior, and dark-theme compatibility before finishing UI work.
