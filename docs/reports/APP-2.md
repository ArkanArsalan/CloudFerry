# APP-2 Open the app on the Conflicts view from Nautilus

**What changed.** `cloudferry-app --view conflicts [--path <abs>]`: only known views, an absolute path, everything else ignored. First launch starts on that view; a second launch hands its args to the running app (Wails v3.1.0 `OnSecondInstanceLaunch`, read from the module source), which shows its window, switches to Conflicts and highlights the matching conflict. Nautilus's "Show conflict versions" now passes `--view conflicts --path <file>`.

**Checks.** `make app`, app gofmt / vet / tests (incl. 2 new arg tests), `make nautilus-test` (10): clean (Planner run).

**UNVERIFIED (Bezon on screen).** The hand-off to an already running app, the event reaching a hidden window, scroll and highlight in the webview.
