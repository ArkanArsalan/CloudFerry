package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goFiles lists the non-test Go files of the module (not the app's
// node_modules or vendored code).
func goFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == ".claude" || d.Name() == "bindings") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestResyncAndApplyLinkPaths pins invariant I1: "--resync" is passed only in
// rclonecmd's link arguments, and the only daemon code that calls ApplyLink is
// the API's LinkApply (the CLI's "link" command is the other, interactive, caller).
// Folder toggles (FR-39) add more user-started paths: the units Manager's
// EnableFolders, DisableFolders and SwitchOnApply, which only the API handlers
// FoldersEnable, FoldersDisable and FolderApply may call (checked below).
func TestResyncAndApplyLinkPaths(t *testing.T) {
	for _, f := range goFiles(t) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `"--resync`) && !strings.HasSuffix(f, "internal/engine/rclonecmd/link.go") {
			t.Errorf("%s passes --resync: only rclonecmd's linkArgs may", f)
		}
		if strings.HasSuffix(f, "internal/engine/rclonecmd/link.go") {
			continue // defines ApplyLink
		}
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, f, b, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range af.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fd, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "EnableFolders" || sel.Sel.Name == "DisableFolders" || sel.Sel.Name == "SwitchOnApply" || sel.Sel.Name == "HomeApply" || sel.Sel.Name == "RootApply") {
					switch {
					case strings.HasSuffix(f, "cmd/cloudferry/folders.go") && (fd.Name.Name == "FoldersEnable" || fd.Name.Name == "FoldersDisable" || fd.Name.Name == "FolderApply"):
					case strings.HasSuffix(f, "cmd/cloudferry/linkjobs.go") && fd.Name.Name == "runLinkJob" && (sel.Sel.Name == "HomeApply" || sel.Sel.Name == "RootApply"):
						// the background worker of the user-started HomeFolderApply / HomeFilesApply (token checked in enqueueLink)
					case strings.HasSuffix(f, "internal/engine/units/home.go") && fd.Name.Name == "autoNewHome" && sel.Sel.Name == "HomeApply":
						// D-048 (d): a new cloud folder on another device, home mode, full runs only
					case strings.HasSuffix(f, "internal/engine/units/units.go") && fd.Name.Name == "autoNew" && sel.Sel.Name == "SwitchOnApply":
						// D-046 (c): a new folder on ONE side only is switched on by a full run
					default:
						t.Errorf("%s: %s calls %s; only the API's FoldersEnable, FoldersDisable and FolderApply (user-started) may", f, fd.Name.Name, sel.Sel.Name)
					}
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "ApplyLink" {
					switch {
					case strings.HasSuffix(f, "cmd/cloudferry/cmd_link.go") && fd.Name.Name == "cmdLink":
					case strings.HasSuffix(f, "cmd/cloudferry/onboarding.go") && fd.Name.Name == "LinkApply":
					case strings.HasSuffix(f, "cmd/cloudferry/app.go") && fd.Name.Name == "ApplyLink":
						// homeGuard: the pass-through that fails closed for a home mode pair (D-048)
					case strings.HasSuffix(f, "internal/engine/units/units.go") && fd.Name.Name == "ApplyLink":
						// the units engine's whole-mode pass-through to the inner engine
					case strings.HasSuffix(f, "internal/engine/units/folders.go") && (fd.Name.Name == "EnableFolders" || fd.Name.Name == "applyUnit"):
					case strings.HasSuffix(f, "internal/engine/units/home.go") && fd.Name.Name == "RootApply":
						// D-048: user-started only (HomeFilesApply, pinned above)
					case strings.HasSuffix(f, "internal/engine/units/disable.go") && fd.Name.Name == "DisableFolders":
						// the folder-toggle flows; their callers are pinned by the test below
					default:
						t.Errorf("%s: %s calls ApplyLink; only cmdLink and the API's LinkApply may", f, fd.Name.Name)
					}
				}
				return true
			})
		}
	}
}
