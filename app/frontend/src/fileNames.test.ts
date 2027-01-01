import test from "node:test";
import assert from "node:assert/strict";
import { readdirSync } from "node:fs";

// Windows file names ignore capitals, and an import leaves the extension out:
// there "./Explorer" would also name explorer.ts, and tsc stops with TS1149.
test("no two source files differ only in capitals or extension", () => {
  const files = readdirSync(new URL(".", import.meta.url), { recursive: true, encoding: "utf8" });
  const byImport = new Map<string, string[]>();
  for (const file of files.filter((f) => /\.tsx?$/.test(f))) {
    const name = file.replace(/\.tsx?$/, "").toLowerCase();
    byImport.set(name, [...(byImport.get(name) ?? []), file].sort());
  }
  assert.deepEqual([...byImport.values()].filter((same) => same.length > 1), []);
});
