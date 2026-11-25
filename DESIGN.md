---
name: CloudFerry
description: Carries your files between your cloud and your desktop, both ways.
colors:
  harbour-navy: "#13324a"
  ferry-yellow: "#f2c230"
  on-navy: "#ffffff"
  channel-blue-text: "#1b5d8c"
  harbour-mist: "#eef2f5"
  card: "#ffffff"
  ink: "#13202c"
  slate-muted: "#55636f"
  hairline: "#d5dde3"
  soft-fill: "#e4eaef"
  button-hover: "#e8eef2"
  bollard-grey: "#7d8b96"
  synced-green: "#17713f"
  underway-blue: "#1a5fb4"
  waiting-amber: "#8a5300"
  needs-you-red: "#c01c28"
  on-bad: "#ffffff"
  night-ground: "#0e1a24"
  night-card: "#15242f"
  night-ink: "#e9eff3"
  night-muted: "#9fb0bd"
  night-hairline: "#2a3b48"
  night-soft: "#1c2e3a"
  night-button-hover: "#243846"
  night-accent: "#6fa6cf"
  night-on-accent: "#0b1620"
  night-accent-text: "#9cc6e6"
  night-line-strong: "#6c7f8d"
  night-rail: "#0a1620"
  night-green: "#6fdc9b"
  night-blue: "#8dbdf5"
  night-amber: "#f0a04b"
  night-red: "#ff8f80"
  night-on-bad: "#2d0a0a"
typography:
  display:
    fontFamily: "Overpass Variable, Overpass, system-ui, sans-serif"
    fontSize: "30px"
    fontWeight: 700
    lineHeight: 1.25
  headline:
    fontFamily: "Overpass Variable, Overpass, system-ui, sans-serif"
    fontSize: "20px"
    fontWeight: 700
    lineHeight: 1.25
  title:
    fontFamily: "Overpass Variable, Overpass, system-ui, sans-serif"
    fontSize: "15px"
    fontWeight: 700
    lineHeight: 1.45
  body:
    fontFamily: "Overpass Variable, Overpass, system-ui, sans-serif"
    fontSize: "15px"
    fontWeight: 400
    lineHeight: 1.45
  body-small:
    fontFamily: "Overpass Variable, Overpass, system-ui, sans-serif"
    fontSize: "13px"
    fontWeight: 400
    lineHeight: 1.45
  label:
    fontFamily: "Overpass Variable, Overpass, system-ui, sans-serif"
    fontSize: "12px"
    fontWeight: 700
    lineHeight: 1.45
    letterSpacing: "0.06em"
  figure:
    fontFamily: "Overpass Mono Variable, Overpass Mono, ui-monospace, monospace"
    fontSize: "14px"
    fontWeight: 500
    lineHeight: 1.45
    fontFeature: "tnum"
rounded:
  plate: "4px"
  card: "6px"
  pill: "999px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "24px"
components:
  button:
    backgroundColor: "{colors.card}"
    textColor: "{colors.ink}"
    rounded: "{rounded.plate}"
    padding: "6px 14px"
    height: "36px"
  button-hover:
    backgroundColor: "{colors.button-hover}"
  button-primary:
    backgroundColor: "{colors.harbour-navy}"
    textColor: "{colors.on-navy}"
    rounded: "{rounded.plate}"
    padding: "6px 14px"
    height: "36px"
  button-primary-big:
    backgroundColor: "{colors.harbour-navy}"
    textColor: "{colors.on-navy}"
    rounded: "{rounded.card}"
    padding: "12px 32px"
    height: "48px"
  button-danger:
    backgroundColor: "transparent"
    textColor: "{colors.needs-you-red}"
    rounded: "{rounded.plate}"
    padding: "6px 14px"
    height: "36px"
  button-danger-fill:
    backgroundColor: "{colors.needs-you-red}"
    textColor: "{colors.on-bad}"
    rounded: "{rounded.plate}"
    padding: "6px 14px"
    height: "36px"
  card:
    backgroundColor: "{colors.card}"
    rounded: "{rounded.card}"
    padding: "14px 16px"
  input:
    backgroundColor: "{colors.harbour-mist}"
    textColor: "{colors.ink}"
    rounded: "{rounded.plate}"
    padding: "9px 12px"
    height: "38px"
  chip:
    typography: "{typography.label}"
    rounded: "{rounded.plate}"
    padding: "2px 8px"
  app-bar:
    backgroundColor: "{colors.harbour-navy}"
    textColor: "{colors.on-navy}"
  tab:
    backgroundColor: "transparent"
    textColor: "{colors.on-navy}"
    padding: "8px 12px 9px"
---

# Design System: CloudFerry

## Overview

**Creative North Star: "The Ferry Timetable"**

Sync is a ferry crossing between two terminals, This computer and iCloud Drive. The app reads like the departures board at a harbour: a navy rail across the top carrying the wordmark and a single yellow ferry, a route board that shows where the ferry is right now, and a timetable of folders with their figures set in mono and right-aligned. The visitor knows within one glance whether files are safe, and acts only when the line shows a break.

The world is calm and flat. Depth comes from a cool harbour-mist ground under white cards with hairline borders, not from shadows. Colour carries meaning, not decoration: one brand navy, one yellow kept to the rail, and four status tones that only ever mean synced, underway, waiting, or needs you. Everything is set in one bundled family, Overpass (transit-signage lettering) with Overpass Mono for every figure.

Density is a desktop utility at about 720 px wide that still works at 480 px. Rows are even and generous (52 px), controls are 36 px tall, and the page asks for attention only by exception.

**Key Characteristics:**
- Harbour-navy rail with a ferry-yellow mark; yellow lives nowhere else.
- Route board: two terminals joined by a line, the ferry riding it at sync progress.
- Folder timetable with uppercase column heads and mono, tabular figures.
- Status by exception: healthy rows carry no chip.
- Signage-plate corners (4 px) on controls and chips, 6 px on cards.
- Flat surfaces, hairline borders, light and dark from the same tokens.

## Colors

A cool harbour palette: navy and mist neutrals, one warm yellow beacon on the rail, and four meaning-only status tones.

### Primary
- **Harbour Navy** (`harbour-navy`): the brand. Fills the app bar, the primary button, a switched-on toggle, the current onboarding stop, the onboarding logo plate, and the focus ring. In dark mode the rail deepens to `night-rail` and the interactive accent lifts to `night-accent` so it stays visible on the night ground.
- **Channel Blue Text** (`channel-blue-text`): accent used as text on light fills, such as a selected segmented-control button and a done onboarding stop.

### Secondary
- **Ferry Yellow** (`ferry-yellow`): the beacon. The ferry glyph in the app bar wordmark, the active tab's 3 px underline, and the ferry glyph on the onboarding logo plate. Always on navy.

### Tertiary (status tones)
- **Synced Green** (`synced-green`): up to date, docked, linked.
- **Underway Blue** (`underway-blue`): syncing, checking, setting up; the filled part of the route line while working.
- **Waiting Amber** (`waiting-amber`): paused, offline, waiting, folder notes that need a read.
- **Needs-You Red** (`needs-you-red`): the delete guard, errors, destructive buttons, the break in the route line.

In dark mode amber lifts to `night-amber`, an orange held clear of ferry yellow so waiting never reads as the beacon.

Each tone tints its surface with `color-mix` (6% for the banner fill, 10-16% for notices, chips and activity icons; 35-55% for borders) rather than using separate tint tokens.

### Neutral
- **Harbour Mist** (`harbour-mist`): the page ground, and the fill of text inputs and the "version" tiles in a conflict.
- **Card White** (`card`): cards, dialogs, toasts, the route terminals' centre.
- **Ink** (`ink`): body text and figures.
- **Slate Muted** (`slate-muted`): secondary text, terminal labels, folder icons, placeholders.
- **Hairline** (`hairline`): card borders, row dividers.
- **Soft Fill** (`soft-fill`): code chips, skeletons, neutral icon wells, the Off chip.
- **Bollard Grey** (`bollard-grey`): button borders, input borders, the switch track when off, the heavier rule above the folder timetable, list markers.

### Named Rules
**The Meaning-Only Tone Rule.** Green, blue, amber and red mean synced, underway, waiting and needs you, nothing else, and are never the only signal: every tone travels with an icon or a word.

**The One Beacon Rule.** Ferry yellow appears only on the navy rail (wordmark glyph, active-tab underline) and on the navy onboarding logo plate. Never on the page ground, never on a card, never as a status.

**The Same Tokens, Two Tides Rule.** Light and dark are the same token names redefined under `prefers-color-scheme: dark`; components never hard-code a scheme colour.

## Typography

**Display Font:** Overpass Variable (with Overpass, system-ui)
**Body Font:** Overpass Variable
**Label/Mono Font:** Overpass Mono Variable (with ui-monospace) for every figure

**Character:** Overpass is highway-signage lettering: plain, open and slightly technical, which makes the timetable read as a timetable. Its mono sibling sets every number so sizes, counts and times line up like departure times.

Both families are bundled locally through @fontsource; nothing loads from a CDN. The middle dot (U+00B7) is taken from a system sans because Overpass spaces it too tightly.

### Hierarchy
- **Display** (700, 30px): the welcome headline in onboarding only.
- **Headline** (700, 20px, 1.25): the route board status line, page titles, onboarding step titles.
- **Title** (700, 15px): card headings. The wordmark in the rail is 17px/700; dialog titles 18px.
- **Body** (400, 15px, 1.45): running text; muted paragraphs cap at 70ch. Rows and buttons use 14px/600; secondary lines 13px.
- **Label** (700, 12px, 0.06em, uppercase): route terminal names and timetable column heads only.
- **Figure** (Overpass Mono, 500, 14px, tabular numerals): folder sizes; 12px for times, progress lines and the onboarding step line; 22px bold for preview counts; 28px with 0.35em tracking for the 2FA code input.

### Named Rules
**The Every-Figure-Is-Mono Rule.** Sizes, counts, times and codes are set in Overpass Mono with `tabular-nums`, right-aligned in columns.

**The Signage-Caps Rule.** Uppercase tracked labels are reserved for real signage: the two route terminals and the timetable column heads. Headings and content stay sentence case.

## Layout

A single centred column, 720px max width with 16px padding (12px under 560px), stacking cards with a 14px gap. Onboarding uses a narrower 640px column, vertically centred under a slim rail. The app bar is sticky and shares the same 720px inner width so the wordmark and tabs align with the cards.

The folder timetable is a flex table: icon (20px), name and note, mono size (88px, right-aligned), a status slot (124px) and the switch. Rows are at least 52px with hairline dividers, a bollard-grey rule above the first row. Below 560px each row becomes a four-column grid (20px icon | name | size, sized to content | 42px switch) and the status chip drops to a second line under the folder name, so the size column ends at the same x on every row; rows without a chip collapse the slot, rows with one grow past 52px. The column heads follow the grid: SIZE right-aligned over the sizes, SYNC over the 42px switch. Also below 560px, conflict versions and preview counts stack to one column and banner actions take the full width. Tabs scroll horizontally rather than wrap.

Spacing steps are 4, 8, 12, 16 and 24px; 6, 10 and 14px appear as half-steps inside rows and cards.

## Elevation & Depth

Flat by default. Depth is tonal: white cards with a 1px hairline border sitting on the harbour-mist ground, and status surfaces tinted with their tone. Shadows exist only on things that float above the page.

### Shadow Vocabulary
- **Dialog lift** (`box-shadow: 0 10px 40px rgba(0,0,0,.3)` with a 50% black backdrop): modal dialogs.
- **Toast lift** (`box-shadow: 0 6px 20px rgb(0 0 0 / .22)`): toasts at the bottom of the window.
- **Switch knob** (`box-shadow: 0 1px 2px rgba(0,0,0,.35)`): the toggle thumb only.

### Named Rules
**The Only-Floaters-Cast-Shadows Rule.** Cards, banners, chips and buttons never carry a shadow. Only dialogs, toasts and the switch knob do.

## Shapes

Signage plates: small, firm corners. Controls, chips, inputs, icon wells and badges take 4px; cards, the banner, dialogs, toasts, notices and the onboarding logo take 6px; the large onboarding button takes 6px. Round shapes are reserved for the route: terminals are 12px rings with a 3px tone border, the ferry marker is a 30px disc with a 2px tone border, the route line is 4px with 2px ends. The switch is the one full pill. Disclosure chevrons are a masked SVG that rotates 90 degrees when open; list markers are squares.

## Components

### Buttons
Firm, plain plates.
- **Shape:** gently squared (4px), 36px minimum height, 14px/600 label, icon gap 6px.
- **Default:** card fill, bollard-grey border, ink text; hover to the button-hover fill.
- **Primary:** harbour-navy fill and border, white text; hover brightens 8%.
- **Danger:** transparent with red text and border; hover adds a 12% red tint. **Danger fill** (red with on-bad text) is used for the one "Review" action when the delete guard holds.
- **Quiet:** borderless muted text. **Link:** underlined accent text.
- **Icon button:** borderless, 28 x 28px; the one documented exception to the 36px minimum, used for dismissing toasts.
- **Big:** onboarding call to action, 17px, 48px tall, 6px corners.
- **Focus:** 2px solid accent outline, 2px offset; on the navy rail the ring is white.
- **Disabled:** 50% opacity.

### Chips
Signage plates for exceptions.
- **Style:** 12px/600, 4px corners, 2px 8px padding, tone text on a 12% tone fill with a 45% tone border, usually with a 12px icon.
- **State:** ok / info / warn / bad tones, plus a neutral **Off** plate (soft fill, hairline border) for folders that stay on this computer. A healthy folder shows no chip; screen readers get a hidden "Synced".

### Cards / Containers
- **Corner Style:** 6px.
- **Background:** card white on harbour mist.
- **Shadow Strategy:** none (see Elevation).
- **Border:** 1px hairline.
- **Internal Padding:** 14px 16px; flush cards hold full-bleed lists.
- **Delete guard card:** red-tinted 5% fill with a 55% red border.

### Inputs / Fields
- **Style:** harbour-mist fill, 1px bollard-grey border, 4px corners, 9px 12px padding, 38px tall, accent caret; labels 14px/600 above.
- **Focus:** the global 2px accent ring.
- **Error:** red border via `aria-invalid`, with a red icon-and-text line below.
- **Switch:** 42 x 24px pill, bollard-grey off, navy on, white knob.

### Navigation
The navy app bar holds the ferry wordmark and the tabs. Tabs are 14px/600 with a 16px icon, muted white at rest, white with an 8% white wash on hover, and the active tab is white with a 3px ferry-yellow underline. The Conflicts tab carries a count badge: a white 4px plate with harbour-navy text (11px/700, 18px minimum width), never a status tone, so the rail keeps one beacon. Under 560px tabs tighten to 13px and scroll sideways.

### Route Board (signature)
The status banner opens with the route: "THIS COMPUTER" terminal, a lane, "ICLOUD DRIVE" terminal. The banner, line, terminals and ferry all take the current status tone.
- **Up to date:** solid green line, ferry docked at iCloud Drive.
- **Syncing:** blue line filled up to the ferry, faded after it; the ferry rides at sync progress (`left` transition 0.6s, ease-out-expo). With no percentage it sits mid-route and bobs 3px.
- **Paused / offline / idle:** dashed line (10px dash, 6px gap) in the tone or muted grey.
- **Delete guard:** red line with a 24px break in the middle where the ferry stops.
Below the line: the 20px headline with a tone icon, a muted detail line, mono progress figures, and actions at the right. The onboarding stepper reuses the route: terminals at each end, numbered mono stops, the ferry in a ring at the current stop, navy fill for done stops.

### Folder Timetable (signature)
Column heads FOLDER · SIZE · SYNC in signage caps (ink, 12px/700), SIZE right-aligned over the sizes and SYNC over the switch, then even 52px rows: muted folder icon, 15px/600 name with an optional 13px note, size in ink (Overpass Mono 14px/500, tabular, never wrapping), the exception chip slot, the switch. At narrow widths the chip sits under the name (see Layout) so figures keep one right edge.

### Progress Bar
A thin underway gauge for folder checks, first links and setup; the status banner uses the route instead.
- **Track:** 8px tall, 2px corners, underway blue at 18% over hairline.
- **Fill:** solid underway blue, 2px corners; width eases over 0.4s (ease-out-expo, the ferry's curve).
- **Indeterminate:** a 35% segment slides across (1.3s, ease-in-out, repeating); under reduced motion it sits full width at 60% opacity.

### Notices and Toasts
Notices: 6px plates with a 10% tone fill and a tone icon. Toasts: white with a 55% tone border and the toast lift; errors stay until dismissed.

## Do's and Don'ts

### Do:
- **Do** keep ferry yellow on navy only: the rail wordmark glyph, the active-tab underline, the onboarding logo plate.
- **Do** pair every status tone with an icon or a word, and use the four tones only for synced, underway, waiting and needs you.
- **Do** show status by exception: a healthy folder row has no chip.
- **Do** set every size, count and time in Overpass Mono with tabular numerals, right-aligned.
- **Do** keep controls at 36px minimum height (the 28px dismiss icon button is the one exception) and the focus ring at 2px solid accent with 2px offset (white on the rail).
- **Do** define colours as tokens and redefine them for dark mode; check every screen at 480px wide.
- **Do** honour `prefers-reduced-motion`: the ferry stops bobbing and stops gliding, all other motion collapses to an instant.
- **Do** reuse the route (terminals, lane, ferry) whenever a screen shows travel between the two sides.

### Don't:
- **Don't** put a shadow on a card, banner, chip or button; shadows are for dialogs, toasts and the switch knob.
- **Don't** use yellow for status, highlights or the page body.
- **Don't** use uppercase tracked labels as decoration above headings; caps belong to the route terminals and the timetable column heads.
- **Don't** load fonts from a CDN or fall back to system faces for display; Overpass is bundled.
- **Don't** round corners past 6px except for the route's round markers and the switch.
