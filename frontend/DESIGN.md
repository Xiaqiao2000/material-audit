# Design System: AI材料自动审核工具 — 精工瑞士审计台 (Swiss Precision)

## 1. Visual Theme & Atmosphere
An architectural, clinical, high-trust audit workbench modeled after Swiss typographic grids and institutional dossier inspection tables. The atmosphere balances high information density with calm structural clarity — crisp `1px` hairlines, zinc-neutral surfaces, tabular monospace coordinates, and zero decorative noise.

- **Taste Spectrum Calibration:** Density `8/10` (Cockpit-Balanced Audit Workbench) · Variance `5/10` (Asymmetric Split Entry & Multi-Pane Inspection, Predictable Grid Evidence) · Motion `4/10` (Tactile, Restrained Hardware-Accelerated Micro-Motion).
- **Dual-Perspective Audit Mental Model (结论驱动 + 验收包双视角审阅):**
  1. **Conclusion-First Point Telemetry (`逐点核验明细 / 跨材料矛盾 / 非合同冗余`):** Opens directly on rule-level verdicts, partial-rerun idempotency controls, absent-deliverable alerts, and code-point-exact verbatim quote inspection.
  2. **Package-First Directory Triage (`按验收包目录核查` 3-Column Workbench):** Answers whether every uploaded file in a multi-folder delivery package was cleanly parsed before reviewing findings — combining a top readability filter bar (`完整读取 / 部分读取·含警告 / 仅原件 / 读取失败`), a left `原始目录` folder tree, a middle `文件读取清单` with compact file-type tags and parse warnings, and a right `单文件关联核验项与引文` pane with dedicated manual-review callouts for degraded scans or raw binaries.

---

## 2. Color Palette & Roles
Strictly one cohesive cool-zinc neutral scale paired with **one** desaturated brand accent (**Cobalt Slate**, saturation `59% < 80%`). Pure black (`#000000`) and purple-blue neon gradients are strictly prohibited.

### Neutral Architecture & Surfaces
- **Architectural Canvas** (`#F5F6F8` / `--bg-canvas`) — Root viewport background and spatial separator between structural panes.
- **Pure Audit Surface** (`#FFFFFF` / `--bg-surface`) — Primary content cards, table rows, active sidebar item fill, and top bar (`52px`).
- **Subtle Well** (`#F0F2F5` / `--bg-subtle`) — Secondary code wells, verbatim quote blocks, filter containers, and neutral chip fills.
- **Light Architectural Rail** (`#ECEEF2` / `--bg-sidebar`) — `224px` left navigation rail and login architectural brief column (`#E2E5EC` hover `--bg-sidebar-hover`, `#FFFFFF` active `--bg-sidebar-active`).
- **Structural Hairline** (`#D8DCE3` / `--border-light`) — `1px` crisp container borders, horizontal table row dividers, and rail right border.
- **Emphasis Rule** (`#B8BFC9` / `--border-strong`) — Table header bottom rules (`1px solid #B8BFC9`), resting button borders, and input hover frames.

### Ink Hierarchy (WCAG AA/AAA Calibrated)
- **Zinc Charcoal Ink** (`#18181B` / `--text-primary`) — Primary headings, key figures, and table row identifiers (`17.7:1` on `#FFFFFF`).
- **Tempered Slate** (`#3F3F46` / `--text-secondary`) — Body copy, secondary descriptions, and inactive rail navigation items (`10.4:1` on `#FFFFFF`, `8.9:1` on `#ECEEF2`).
- **Calibrated Muted** (`#646973` / `--text-muted`) — Table column headers, timestamps, helper captions, and rail section labels (`>= 4.67:1` across `#FFFFFF`, `#F5F6F8`, `#F3F4F6`, and `#ECEEF2`).

### Single Brand Accent & Evidence Marker
- **Cobalt Slate** (`#284B9A` / `--brand-primary`, `HSL(222, 59%, 38%)`) — Sole interactive accent for primary CTAs, `3px` active rail/tab indicators, and `:focus-visible` outlines.
- **Cobalt Deep Hover** (`#1F3C7D` / `--brand-primary-hover`) — Tactile hover/active shade for primary buttons.
- **Cobalt Tint Surface** (`#EBF0FA` / `--brand-primary-soft`) & **Cobalt Tint Border** (`#BAC8E8` / `--brand-primary-border`) — Selected row/citation tint and soft action buttons.
- **Deep Slate Anchor** (`#1E293B` / `--brand-navy`) — Neutral dark slate for compact user/admin monogram badges without introducing a second chromatic hue.
- **Amber Marker Fill** (`#FEF08A` / `--highlight-bg`) & **Umber Marker Ink** (`#543B0B` / `--highlight-ink`) — Code-point-accurate verbatim quote and spreadsheet cell hit highlight (`9.4:1` contrast).

### Calibrated Semantic Status Palette (Always Paired with SVG Icon + Label)
Per WCAG 1.4.1, color never conveys verdict, parse readability, or rule severity alone; every status chip pairs an inline `@element-plus/icons-vue` or `1.75px`-stroke SVG icon with explicit text:
- **Verified Pass (`通过 / 完整读取`):** Ink `#16653E` (`--status-pass`) · Fill `#EAF6EF` (`--status-pass-bg`) · Border `#B6DFC7` (`--status-pass-bd`).
- **Discrepancy Fail (`不符 / 读取失败`):** Ink `#B42B25` (`--status-fail`) · Fill `#FCECEB` (`--status-fail-bg`) · Border `#F0C0BD` (`--status-fail-bd`).
- **Missing or Warning (`缺失 / 部分读取·含警告`):** Ink `#925210` (`--status-missing`) · Fill `#FDF4E6` (`--status-missing-bg`) · Border `#EBD1A7` (`--status-missing-bd`).
- **Manual Doubt (`存疑 / 待人工核对`):** Ink `#534785` (`--status-doubt`) · Fill `#F1EFF9` (`--status-doubt-bg`) · Border `#CFC8E8` (`--status-doubt-bd`).
- **Incomplete or Raw (`核验未完成 / 仅原件`):** Ink `#475569` (`--status-incomplete`) · Fill `#EEF1F4` (`--status-incomplete-bg`) · Border `#CBD2DC` (`--status-incomplete-bd`).
- **Global Mandatory (`全局必审底线`):** Ink `#9F1D35` (`--status-mandatory`) · Fill `#FDF0F2` (`--status-mandatory-bg`) · Border `#ECC5CD` (`--status-mandatory-bd`).

---

## 3. Typography Rules
- **Sans-Serif UI Stack (`--font-sans`):** `"PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "SF Pro Text", "Segoe UI", system-ui, sans-serif`.
- **Tabular Monospace Stack (`--font-mono`):** `"JetBrains Mono", "SFMono-Regular", "Cascadia Mono", Consolas, monospace` with `font-variant-numeric: tabular-nums`.
- **Mandatory Monospace & Tabular-Nums Scope:** Every audit ID, rule code (`TIME-02`, `MAND-01`), version label (`v3`), SHA-256 hash, spreadsheet cell locator (`工单台账!E18:F18`), character offset, HTTP status code (`403`, `404`), model latency (`ms`), file size, count, and timestamp MUST render with `tabular-nums` (`.mono-text` or `.tabular-nums`).
- **Controlled Scale Hierarchy:**
  - Page Title: `20px` (`font-weight: 600`, `line-height: 1.3`, tight tracking `-0.01em`, `#18181B`).
  - Section / Card Header: `15px` (`font-weight: 600`, `#18181B`).
  - Standard Body & Form Controls: `14px` (`line-height: 1.5`, max `65ch` on narrative descriptions).
  - Dense Table & Workbench Body: `13px` (`line-height: 1.5`).
  - Column Headers & Telemetry Captions: `12px` (`font-weight: 600`, `#646973`).
- **Strict Font Bans:** `Inter` is strictly banned across all stylesheets and components. Generic serif fonts (`Times New Roman`, `Georgia`, `Garamond`, `Palatino`) are banned in all UI and dashboard surfaces.

---

## 4. Component Stylings
- **Architectural Light Rail & Topbar (`UserLayout` / `AdminLayout`):**
  - Desktop left rail fixed at `224px` width on `#ECEEF2` with `1px solid #D8DCE3` right border and `100dvh` sticky height.
  - Brand mark uses a flat `32px x 32px` `#284B9A` square (`4px` radius) with crisp white glyph — zero gradient, zero drop-shadow glow.
  - Active navigation item uses `#FFFFFF` background, `1px solid #D8DCE3` frame, and a `3px solid #284B9A` left bar (`border-left`), preserving layout geometry and degrading cleanly to `Highlight` borders in Windows Forced Colors mode.
  - Slim `52px` `#FFFFFF` sticky header with `1px solid #D8DCE3` bottom border, page title, monospace route indicator, SVG+text role chip, and compact account trigger.
- **Buttons:**
  - Crisp `4px` (`--radius-sm`) corners, `1px` structural borders, zero outer glow.
  - Tactile active push (`transform: translateY(1px)`) with `cubic-bezier(0.22, 1, 0.36, 1)`.
- **Swiss Data Tables (`.el-table`):**
  - Never use `<el-table border stripe>` vertical grid cages or zebra stripes.
  - Header uses `#F3F4F6` background, `#646973` `12px` `600` text, and `1px solid #B8BFC9` bottom border.
  - Body rows use `#FFFFFF` fill, `1px solid #D8DCE3` horizontal row dividers, zero inner vertical borders, `#F7F8FA` hover, and `#EEF2FA` selected state.
- **Underline Tabs (`.el-tabs`):**
  - Constant `font-weight: 600` across inactive and active states so switching tabs never shifts horizontal width.
  - Active indicator is a crisp `3px` `#284B9A` bottom bar over a `1px solid #D8DCE3` track.
- **Semantic Chips (`.swiss-chip`):**
  - `4px` radius, `2px 8px` padding, `12px` `600` text, `1px` calibrated semantic border, inline `13px` SVG icon + text label.
- **Forms, Dialogs & Callouts:**
  - Top-aligned form labels (`label-position="top"`), explicit validation messages below inputs, `2px solid #284B9A` focus rings.
  - Warning/unreadable callouts use `3px` semantic left borders (`#925210` or `#B42B25`) on tinted wells (`#FDF4E6` / `#FCECEB`) to flag blurry scans, raw attachments, or session-invalidating security actions.

---

## 5. Layout Principles & Responsive Strategy
- **Spatial Separation:** Every component occupies a distinct spatial zone with `1px` borders or `#F5F6F8` canvas gutters; never overlap text or stack floating decorative layers.
- **Asymmetric & Purposeful Grids:**
  - Login screen uses a `1.15fr / 0.85fr` asymmetric architectural split (`#ECEEF2` numbered `01 / 02 / 03` invariant brief paired with `#FFFFFF` authentication panel), collapsing cleanly below `820px`.
  - Package directory inspection uses a `220px | minmax(0, 1fr) | 380px` 3-column workbench, collapsing into a single-column flow below `960px`.
  - Main content containers cap width at `1520px` (user workspace) and `1320px` (admin console) with `min-height: 100dvh` (never `100vh`).
- **Mobile-First Collapse (`< 768px`):**
  - Desktop `224px` sidebar hides below `768px` and transitions into an accessible left drawer (`el-drawer`) triggered from a `44px x 44px` minimum touch-target menu button in the `52px` top header.
  - Dialogs constrain width via `max-width: calc(100vw - 24px)` with zero horizontal viewport overflow.

---

## 6. Motion, Accessibility & Forced-Colors
- **Hardware-Accelerated Micro-Motion:** Animate `transform`, `opacity`, and `color`/`background-color` only (`120ms–160ms`, `cubic-bezier(0.22, 1, 0.36, 1)`). Never animate layout box dimensions (`width`, `height`, `top`, `left`).
- **Reduced Motion (`prefers-reduced-motion: reduce`):** Collapse all transition and animation durations to `0.01ms` immediately.
- **Windows High Contrast (`forced-colors: active`):** Enforce `CanvasText` structural borders on chips, buttons, and cards; `Highlight` `3px`/`4px` borders on active rail links and active tabs; and `Highlight`/`HighlightText` outlines on verbatim quote `<mark>` and `.quote-highlight` spans.

---

## 7. Anti-Patterns (Strictly Banned)
- **No Emojis Anywhere:** Never render Unicode emojis in navigation, headers, empty states, status badges, alerts, or documentation; use crisp geometric SVG icons exclusively.
- **No `Inter` or Serif Fonts:** Never load or specify `Inter`, `Times New Roman`, `Georgia`, or `Garamond`.
- **No Pure Black (`#000000`):** Always anchor dark text and borders in calibrated Zinc Charcoal (`#18181B`).
- **No Neon Glows or Purple/Blue Gradients:** Never use dark-navy-to-royal-blue gradients, radial `#dbeafe` backdrops, purple outer glows, or gradient text headers.
- **No `<el-table border stripe>` Grid Cages:** Never render inner vertical cell borders or alternating zebra row stripes on data tables.
- **No Color-Only Status Dots:** Never indicate pass/fail/warning/parse states using colored dots alone without shape icons and explicit Chinese labels.
- **No Fabricated Metrics or Cliché Copy:** Never invent fake SLA percentages, placeholder filler (`Acme`, `John Doe`, `SYSTEM // 2025`), or marketing buzzwords; bind strictly to real `/api/*` telemetry and honest empty states.
