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
			filter := ""
			for i, f := range fields {
				if f == "-run" || f == "-skip" || f == "-tags" {
					filter = f + " " + fields[i+1]
				}
			}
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
			if pattern, ok := strings.CutPrefix(filter, "-run "); ok && strings.HasPrefix(pattern, `"$`) && parts[pkg]["-skip "+pattern] {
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
