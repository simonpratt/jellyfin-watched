# Designs

This app's screens in the House design system (dark, @2x). They are rendered from the real templates with fictional fixture data and stand-in posters, so they match the shipped markup. The same screens are on the "jellyfin-watched" design canvas in claude.ai.

- `Movies · dark@2x.png`, `TV shows · dark@2x.png`, `Password · dark@2x.png`: desktop, 1440 wide.
- `Movies · phone@2x.png`, `TV shows · phone@2x.png`, `Password · phone@2x.png`: phone, 390 wide.
- `States@2x.png`: loading, stale (refresh failed), empty library, no search match, failed request, refreshing.
- `Components@2x.png`: every component and variant (the gallery, `tmp/gallery.html`).
- `Tokens, type and favicon@2x.png`: `tokens.css` as swatches and sizes.
- `tokens.css`: House `tokens.json` as CSS variables, plus the app's additions marked "app" (also added to House).

## Changelog

- **2026-12-13** Full refresh to House, replacing the "Spool" designs:
  - IBM Plex Sans throughout (no mono); tabular figures for numbers.
  - A sidebar from 960px and a bottom tab bar below it, with a 64px page header that carries the summary and refresh.
  - Posters lead every row at 64×96, or 48×72 on a phone; the library is never a table.
  - Header labels sort the list (a second click reverses), and a native select sorts on narrow screens.
  - Users are House tags: a dot in series-1…8 (then series-other) and their name, replacing the two-letter codes. A ring marks a user in progress.
  - Notices use House banners: warning for a stale snapshot, error for a failed request.
  - A skeleton replaces the loading hairline.
