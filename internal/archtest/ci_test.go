package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The Windows tests run in parts at the same time (.github/workflows/ci.yml).
// No test may fall out of every part: each package with tests is run whole, or
// as the two halves -run and -skip of one pattern, and each part has a job.
// A run with -run, -skip, -short or -tags is never whole.
func TestWindowsCIRunsEveryTest(t *testing.T) {
	root := filepath.Join("..", "..")
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	yml := strings.ReplaceAll(string(b), "\r\n", "\n") // a checkout on Windows
	_, job, ok := strings.Cut(yml, "\n  windows:\n")
	if !ok {
		t.Fatal("no windows job")
	}
	if next := regexp.MustCompile(`(?m)^  \S`).FindStringIndex(job); next != nil {
		job = job[:next[0]]
	}
	m := regexp.MustCompile(`(?m)^\s*group: \[(.*)\]$`).FindStringSubmatch(job)
	if m == nil {
		t.Fatal("no matrix of groups")
	}
	groups := strings.Split(m[1], ", ")

	var whole, used []string
	parts := map[string]map[string]bool{} // package: "-run $P" and "-skip $P"
	for _, step := range strings.Split(job, "\n      - ") {
		if g := regexp.MustCompile(`matrix\.group == '([^']+)'`).FindStringSubmatch(step); g != nil {
			if !slices.Contains(groups, g[1]) {
				t.Errorf("a step is for the group %q, which no job has", g[1])
			}
			used = append(used, g[1])
		}
		for _, line := range regexp.MustCompile(`(?m)run: go test .*$`).FindAllString(step, -1) {
			fields := strings.Fields(line)
			filter := filtersOf(fields)
			for _, f := range fields {
				if !strings.HasPrefix(f, "./") {
					continue
				}
				if filter == "" {
					whole = append(whole, f)
					continue
				}
				if parts[f] == nil {
					parts[f] = map[string]bool{}
				}
				parts[f][filter] = true
			}
		}
	}
	for _, g := range groups {
		if !slices.Contains(used, g) {
			t.Errorf("the group %q has no step", g)
		}
	}
	halves := func(pkg string) bool {
		for filter := range parts[pkg] {
			// One pattern and no other filter: a half of a short or tagged run is no half.
			pattern, ok := strings.CutPrefix(filter, "-run ")
			if ok && strings.HasPrefix(pattern, `"$`) && !strings.Contains(pattern, " ") && parts[pkg]["-skip "+pattern] {
				return true
			}
		}
		return false
	}
	covered := func(pkg string) bool {
		return halves(pkg) || slices.ContainsFunc(whole, func(w string) bool {
			if tree, ok := strings.CutSuffix(w, "/..."); ok {
				return pkg == tree || strings.HasPrefix(pkg, tree+"/")
			}
			return pkg == w
		})
	}

	missing := map[string]bool{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// app is another module, with its own Windows job.
			if name := d.Name(); path != root && (name == "app" || name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".")) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		if pkg := "./" + filepath.ToSlash(rel); !covered(pkg) {
			missing[pkg] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for pkg := range missing {
		t.Errorf("the tests of %s are in no part of the Windows job", pkg)
	}
}

// filtersOf are the flags of a go test call that leave tests out, each written
// as "-flag value", and "" for a run of every test.
func filtersOf(fields []string) string {
	var out []string
	for i, f := range fields {
		name, value, joined := strings.Cut(f, "=")
		switch name {
		case "-short":
			out = append(out, f)
		case "-run", "-skip", "-tags":
			if !joined && i+1 < len(fields) {
				value = fields[i+1]
			}
			out = append(out, name+" "+value)
		}
	}
	return strings.Join(out, " ")
}

func TestFiltersOfAPartOfTheTests(t *testing.T) {
	for line, want := range map[string]string{
		"go test -count=1 -v -timeout 30m ./internal/journal": "",
		`go test -run "$env:S" ./a`:                           `-run "$env:S"`,
		`go test -run="$env:S" ./a`:                           `-run "$env:S"`,
		`go test -skip "$env:S" ./a`:                          `-skip "$env:S"`,
		"go test -skip=X ./a":                                 "-skip X",
		"go test -short ./a":                                  "-short",
		"go test -short=true ./a":                             "-short=true",
		"go test -tags explorer ./a":                          "-tags explorer",
		"go test -tags=explorer ./a":                          "-tags explorer",
		"go test -tags explorer -run Explorer ./a":            "-tags explorer -run Explorer",
	} {
		if got := filtersOf(strings.Fields(line)); got != want {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}
