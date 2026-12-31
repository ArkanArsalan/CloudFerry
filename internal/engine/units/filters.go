package units

import (
	"fmt"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// rootExcludes are the fixed lines that keep the root unit out of every
// top-level folder. They never change (D-040 (1)): changing them would force
// a resync of every pair.
const rootExcludes = "- /*/\n- /*/**\n"

// rootFilters is the root unit's filters file: the pair's lines, then the
// fixed lines. The pair's first line "+ .cloudferry-marker" (it keeps the
// marker visible to the access check) matches at any depth, so it would let
// the markers of the top-level folders into the root unit before the fixed
// lines could exclude them, and the root unit would fail its access check
// whenever a folder is missing on one side. It is anchored to the root here.
func rootFilters(pair []byte) []byte {
	b := []byte(strings.Replace(string(pair), "+ .cloudferry-marker\n", "+ /.cloudferry-marker\n", 1))
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	return append(b, rootExcludes...)
}

// folderFilters translates the pair's filters file for the unit of one
// top-level folder. Lines that are not root-anchored (no leading "/" after the
// rule sign), comments and blank lines are copied. A root-anchored line whose
// first component is exactly the folder loses that component ("/Work/build"
// becomes "/build"); one whose first component is a different literal name
// applies to the root only and is dropped. A line it cannot translate with
// certainty is an error: a glob in the first component followed by more path,
// or a line that names the folder itself.
func folderFilters(pair []byte, folder string) ([]byte, error) {
	var out strings.Builder
	// The shortcuts at the start are those of the top of the pair only.
	for _, line := range strings.SplitAfter(string(engine.SetShortcutRules(pair, nil)), "\n") {
		if line == "" {
			continue
		}
		text := strings.TrimRight(line, "\r\n")
		if len(text) < 3 || (text[0] != '+' && text[0] != '-') || text[1] != ' ' || text[2] != '/' {
			out.WriteString(strings.TrimRight(line, "\r\n") + "\n")
			continue
		}
		sign, pat := text[:2], text[2:] // pat starts with "/"
		first, rest, more := strings.Cut(pat[1:], "/")
		switch {
		case strings.ContainsAny(first, `*?[]{}\`):
			if more {
				return nil, fmt.Errorf("units: cannot apply the ignore rule %q to folder %q: it names folders with a pattern; rewrite it without a leading \"/\" or name the folder", text, folder)
			}
			// Only matches entries directly in the pair root: root only.
		case first != folder:
			// Another folder, or a root file: root only.
		case !more || rest == "":
			return nil, fmt.Errorf("units: the ignore rule %q ignores the folder %q itself, so it cannot be synced as a folder", text, folder)
		default:
			out.WriteString(sign + "/" + rest + "\n")
		}
	}
	return []byte(out.String()), nil
}

// homeRootHead are the fixed first lines of the root unit's filters in home
// mode (D-048). The marker is the only hidden entry let through; every other
// hidden entry, every folder and everything below a folder is excluded, so the
// unit sees only the visible files directly in the home folder, and nothing
// below the top level or hidden (CloudFerry's own directories, keys, caches)
// is ever read, listed or changed. They never change (D-040 (1)).
const homeRootHead = "+ /.cloudferry-marker\n- /.*\n- /.*/**\n- /*/\n- /*/**\n"

// homeRootFilters is the root unit's filters file in home mode: the fixed head,
// then the pair's ignore lines (without the pair's own marker line, which is
// not anchored and has been dealt with by the head).
func homeRootFilters(pair []byte) []byte {
	b := []byte(homeRootHead)
	for _, line := range strings.SplitAfter(string(pair), "\n") {
		if line == "" || strings.TrimRight(line, "\r\n") == "+ .cloudferry-marker" {
			continue
		}
		b = append(b, strings.TrimRight(line, "\r\n")+"\n"...)
	}
	return b
}

// rootFiltersFor is the root unit's filters file for a pair in state st.
func rootFiltersFor(st State, pair []byte) []byte {
	if st.HomeMode {
		return homeRootFilters(pair)
	}
	return rootFilters(pair)
}
