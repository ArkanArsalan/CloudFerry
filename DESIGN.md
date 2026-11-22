---
name: CloudFerry
description: Carries your files between your cloud and your desktop, both ways.
colors:
  accent: "#1c71d8"
  accent-dark: "#78aeed"
  on-accent: "#ffffff"
  synced-green: "#17713f"
  syncing-blue: "#1a5fb4"
  waiting-amber: "#8a5300"
  needs-you-red: "#c01c28"
  paper: "#fafafb"
  card: "#ffffff"
  ink: "#241f31"
  ink-muted: "#5e5c64"
  hairline: "#dcdce0"
  soft-fill: "#f1f1f3"
  button-fill: "#f4f4f6"
  switch-track: "#85858f"
  accent-text: "#1a5fb4"
  line-strong: "#85858f"
  on-bad: "#ffffff"
  night: "#1e1e22"
  night-card: "#2b2b30"
  night-ink: "#f2f2f4"
  night-muted: "#adadb5"
  night-hairline: "#43434b"
typography:
  display:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, Cantarell, sans-serif"
    fontSize: "30px"
    fontWeight: 700
    lineHeight: 1.2
  headline:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, Cantarell, sans-serif"
    fontSize: "20px"
    fontWeight: 700
    lineHeight: 1.3
  title:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, Cantarell, sans-serif"
    fontSize: "15px"
    fontWeight: 700
    lineHeight: 1.45
  body:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, Cantarell, sans-serif"
    fontSize: "15px"
    fontWeight: 400
    lineHeight: 1.45
  label:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, Cantarell, sans-serif"
    fontSize: "12px"
    fontWeight: 600
    lineHeight: 1.3
rounded:
  sm: "8px"
  md: "12px"
  card: "14px"
  lg: "18px"
  pill: "999px"
spacing:
  xs: "6px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "24px"
components:
  button-default:
    backgroundColor: "{colors.button-fill}"
    textColor: "{colors.ink}"
    rounded: "{rounded.sm}"
    padding: "6px 14px"
    height: "36px"
  button-primary:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.on-accent}"
    rounded: "{rounded.sm}"
    padding: "6px 14px"
    height: "36px"
  button-big:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.on-accent}"
    rounded: "{rounded.pill}"
    padding: "12px 32px"
    height: "48px"
  card:
    backgroundColor: "{colors.card}"
    textColor: "{colors.ink}"
    rounded: "{rounded.card}"
    padding: "14px 16px"
  chip-synced:
    textColor: "{colors.synced-green}"
    rounded: "{rounded.pill}"
    padding: "2px 9px"
  input:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.sm}"
    padding: "9px 12px"
    height: "38px"
---

# Design System: CloudFerry

## Overview

**Creative North Star: "The Quiet Ferry"**

CloudFerry looks like it belongs on a GNOME desktop: calm, flat, rounded, and unhurried. The interface is a status window for a background service, so its job is to disappear while all is well and speak clearly when something needs the user. Reassurance comes from honest state and plain words, not from decoration.

Density is relaxed: cards on a pale canvas, soft hairline borders, generous padding, one blue accent. Color carries meaning (green, blue, amber, red) and is always paired with an icon or a word. The product is about trust in your files, so the surface avoids anything flashy that would make sync feel risky.

**Key Characteristics:**
- Libadwaita-flavored: rounded cards, hairline borders, flat surfaces, system fonts.
- One accent (blue) plus four status tones used as meaning, never as decoration.
- Light and dark mode through `prefers-color-scheme`, with a forced override for demos.
- Works from 480 px to 720 px wide; the 720 px column is centered.
- Plain words in every label; icons accompany every status color.

## Colors

A cool-neutral canvas, one blue accent, and four status tones that mean sync state.

### Primary
- **Ferry Blue** (#1c71d8 light, #78aeed dark): primary buttons, active tab, links, switches that are on, focus ring, folder and card icons. Text on it is white (light) or deep navy #0f1b2d (dark).

### Secondary (status tones)
- **Synced Green** (#17713f / #6fdc9b): synced, done, success chips and notices.
- **Syncing Blue** (#1a5fb4 / #8dbdf5): in progress and informational; progress bars.
- **Waiting Amber** (#8a5300 / #f2c35f): paused, offline, waiting, count badges, cautions.
- **Needs-You Red** (#c01c28 / #ff8f80): errors, conflicts needing a choice, delete guard, danger buttons.

### Neutral
- **Pale Paper** (#fafafb / #1e1e22): page background and input fill.
- **Card White** (#ffffff / #2b2b30): cards, app bar, dialogs.
- **Ink** (#241f31 / #f2f2f4): body text.
- **Quiet Ink** (#5e5c64 / #adadb5): secondary text, inactive tabs.
- **Hairline** (#dcdce0 / #43434b): all borders and dividers.
- **Soft Fill** (#f1f1f3 / #34343a): icon tiles, off chips, inline code.
- **Switch Track and Strong Line** (#85858f / #7a7a85): off toggles and the border of text inputs; both at least 3:1 on the card.
- **Accent Text** (#1a5fb4 / #8dbdf5): text of the active tab and filter on its accent tint (4.5:1 or better). **On-Bad** (#ffffff / #2d0a0a): text on solid red buttons.

### Named Rules
**The Meaning-Only Rule.** Green, blue, amber and red appear only to state sync status. They are never used to decorate.
**The Never-Color-Alone Rule.** Every status tone ships with an icon or a word.
**The Tint-Don't-Fill Rule.** Status surfaces are the tone at about 9 to 16 percent over the card, with a tone border at about 45 percent; solid fills are for primary and danger-fill buttons only.

## Typography

**Display, Body and Label Font:** the system UI stack (`system-ui`, Segoe UI, Roboto, Cantarell). No web fonts, by design (offline webview, native feel).

**Character:** neutral and native. Hierarchy comes from weight and size steps, not from typeface contrast.

### Hierarchy
- **Display** (700, 30px, 1.2): the welcome headline only.
- **Headline** (700, 20px): page titles and setup-card headings.
- **Title** (700, 15px; 14px/600 for sub-items): card headings, banner headline at 17px.
- **Body** (400, 15px, 1.45): all running text; muted copy at 13px.
- **Label** (600, 12px to 14px): chips, tabs, buttons, form labels. Numbers use tabular figures.

### Named Rules
**The System-Font Rule.** Never load a web font; the app must look native on Fedora, Ubuntu and others.

## Layout

A single centered column, max 720 px (640 px for focused onboarding screens, vertically centered), 16 px page padding, 12 to 14 px gaps between cards. A sticky app bar holds the title and tabs. Rows inside cards use 10 px vertical and 14 px horizontal padding and are separated by hairlines rather than gaps. Below 560 px the padding tightens to 12 px, tabs shrink, two-column version pickers and 3-up count tiles collapse to one column. Spacing steps in use: 4, 6, 8, 12, 16, 24.

## Elevation & Depth

Flat by default. Depth is tonal: cards are lighter than the canvas in light mode and lighter than the canvas in dark mode, separated by a 1 px hairline. Shadows exist only for things that float over content.

### Shadow Vocabulary
- **Dialog** (`box-shadow: 0 10px 40px rgba(0,0,0,.3)` over a 50% black backdrop): modal dialogs.
- **Toast** (`box-shadow: 0 6px 20px rgb(0 0 0 / .22)`): transient notifications.
- **Switch thumb** (`0 1px 2px rgba(0,0,0,.35)`): the toggle knob.

### Named Rules
**The Flat-Until-Floating Rule.** Only overlays and the switch thumb cast shadows. Cards never do.

## Shapes

Soft and rounded, tiered by size: 8 px for buttons and inputs, 10 to 12 px for list groups and inner tiles, 14 px for cards, 16 to 18 px for dialogs and setup cards, full pill for chips, segmented filters and the single large call-to-action. Status icons sit in circles (46 px banner, 32 px activity); folder icons in 10 px-radius 36 px tiles. Borders are always 1 px hairline.

## Components

### Buttons
- **Shape:** 8 px radius, 36 px min height, 14 px text, icon-and-label with 6 px gap.
- **Default:** button fill with hairline border; hover darkens one step.
- **Primary:** Ferry Blue fill, white text, weight 600; hover brightens 8%.
- **Danger:** outlined red; **danger-fill** solid red only for the final confirm.
- **Quiet / link:** no border, muted or blue text.
- **Big:** pill, 48 px, 17px text, once per welcome screen.
- **Disabled:** 50% opacity. **Focus:** 2 px accent outline, 2 px offset.

### Chips
Pill, 12px/600, tone text on a 14% tone tint; `off` uses Soft Fill with muted text. Always includes an icon or word.

### Cards / Containers
14 px radius, Card White, 1 px hairline, 14 by 16 px padding, no shadow. `flush` cards hold edge-to-edge lists. Guard cards tint red 5% with a red-leaning border.

### Inputs / Fields
8 px radius, 1 px hairline, Pale Paper fill, 38 px min height, label above in 14px/600. Invalid: red border plus an icon and message. The 2FA code field is 28px with wide letter spacing, centered.

### Navigation
Sticky app bar on Card White with a hairline bottom border. Tabs are 8 px-radius text buttons; the active tab is accent text on a 16% accent tint. Count badges are amber pills. Tabs scroll horizontally on narrow windows.

### Status Banner (signature)
The top-of-screen answer to "is everything OK". A tone-tinted card with a 46 px tone circle icon, headline, one line of detail, optional progress bar and actions. Syncing shows a slow spinning icon; reduced motion removes it.

### Folder Row (signature)
A hairline-separated row: tile icon, name and path, size (tabular), then a 42 by 24 px switch. Rows carry no tint and no chip while healthy (the switch says "on"); a chip appears only for exceptions: Off, Waiting (clock icon), Checking, Paused, Offline, Needs you and the like. Check results and progress appear beneath, indented 46 px.

### Switch
Pill track, white thumb that slides 18 px; accent when on; accent focus outline.

### Toasts and Dialogs
Toasts are centered at the bottom with a tone-colored icon and border. Dialogs are 500 px (640 wide), 16 px radius, rise in over .2s.

## Do's and Don'ts

### Do:
- **Do** use the four status tones only for sync state, and pair each with an icon or word.
- **Do** keep surfaces flat: hairline borders on cards, shadows only on dialogs and toasts.
- **Do** use CSS variables for every color so light and dark both work, and test both.
- **Do** keep labels in plain language; say "kept both versions", "trash", "needs you".
- **Do** keep touch and click targets at 36 px or more and show a 2 px accent focus ring.
- **Do** keep layouts working at 480 px and honor `prefers-reduced-motion`.
- **Do** show status by exception: a healthy folder shows no chip; error toasts stay until dismissed; while the delete guard is showing, it is the only place to act.

### Don't:
- **Don't** introduce web fonts or a second typeface.
- **Don't** show technical terms (rclone, bisync, resync, unit, pair) or say "deleted permanently".
- **Don't** use color as the only signal.
- **Don't** add heavy shadows, gradients or decoration to cards. The only gradient is the app logo tile.
- **Don't** show a green or "synced" look when state is paused, offline or logged out.
