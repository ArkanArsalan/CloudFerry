//go:build windows && explorer

package windows

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestExplorerProbe(t *testing.T) {
	comThread(t)
	root := longPath(t, t.TempDir())
	t.Logf("short %q long %q", os.TempDir(), root)
	odd := "in Jörg & %TEMP% ^(x) 'q' 日本"
	in, out, in2 := filepath.Join(root, "in"), filepath.Join(root, "out"), filepath.Join(root, odd)
	for _, d := range []string{filepath.Join(in, "sub"), out, in2} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(in, "f.txt"), filepath.Join(in, "g.txt"), filepath.Join(out, "f.txt"), filepath.Join(root, "top.txt"), filepath.Join(in2, "a % b.txt")} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	q := func(s string) string { return `"` + s + `"` }
	under := func(prop, d string) string { return prop + ":=" + q(d) + " OR " + prop + ":~<" + q(d+`\`) }
	variants := map[string]string{
		"V-none":       "",
		"V-never":      `System.FileName:="no such name"`,
		"V-display":    under("System.ItemPathDisplay", in),
		"V-parsing":    under("System.ParsingPath", in),
		"V-parsingUP":  under("System.ParsingPath", strings.ToUpper(in)),
		"V-odd":        under("System.ParsingPath", in2),
		"V-folderpath": `System.ItemFolderPathDisplay:=` + q(root),
		"V-folderpars": `System.ParsingPath:~<` + q(root+`\`) + ` AND NOT System.ParsingPath:~<` + q(in+`\`),
		"V-filesonly":  `System.ItemFolderPathDisplay:=` + q(root) + ` AND System.ItemType:<>"Directory"`,
		"V-isfolder":   under("System.ItemPathDisplay", root) + " AND System.IsFolder:=System.StructuredQueryType.Boolean#False",
		"V-many": func() string {
			c := under("System.ParsingPath", in)
			for i := range 200 {
				c = under("System.ParsingPath", filepath.Join(root, strings.Repeat("x", 100), string(rune('a'+i%26)))) + " OR " + c
			}
			return c
		}(),
	}
	classes := []string{`*`, `Directory`, `Directory\Background`}
	set := func(path string, values map[string]string) {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		defer k.Close()
		for n, v := range values {
			if err := k.SetStringValue(n, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	var made []string
	defer func() {
		for _, p := range made {
			deleteTree(t, p)
		}
	}()
	for _, c := range classes {
		base := `Software\Classes\` + c + `\shell\`
		for name, cond := range variants {
			p := base + "CFProbe" + name
			made = append(made, p)
			values := map[string]string{"MUIVerb": name}
			if cond != "" {
				values["AppliesTo"] = cond
			}
			set(p, values)
			set(p+`\command`, map[string]string{"": `cmd.exe /c rem`})
		}
		p := base + "CFProbeCascade"
		made = append(made, p)
		set(p, map[string]string{"MUIVerb": "Cascade", "SubCommands": "", "AppliesTo": under("System.ParsingPath", in), "MultiSelectModel": "Single"})
		set(p+`\shell\1a`, map[string]string{"MUIVerb": "First"})
		set(p+`\shell\1a\command`, map[string]string{"": `cmd.exe /c rem`})
		set(p+`\shell\2b`, map[string]string{"MUIVerb": "Second"})
		set(p+`\shell\2b\command`, map[string]string{"": `cmd.exe /c rem`})
		p = base + "CFProbeOpen"
		made = append(made, p)
		set(p, map[string]string{"MUIVerb": "Open", "SubCommands": ""})
		set(p+`\shell\1a`, map[string]string{"MUIVerb": "Only"})
		set(p+`\shell\1a\command`, map[string]string{"": `cmd.exe /c rem`})
	}
	show := func(what string, cm *comObject) {
		var seen []string
		for _, e := range read(t, cm) {
			if strings.HasPrefix(e.text, "V-") {
				seen = append(seen, e.text)
			}
			if e.text == "Cascade" || e.text == "Open" {
				var subs []string
				for _, s := range e.sub {
					subs = append(subs, s.text)
				}
				seen = append(seen, e.text+"["+strings.Join(subs, ",")+"]")
			}
		}
		cm.release()
		t.Logf("%-22s %v", what, seen)
	}
	show("file in", itemsMenu(t, filepath.Join(in, "f.txt")))
	show("file out", itemsMenu(t, filepath.Join(out, "f.txt")))
	show("file top", itemsMenu(t, filepath.Join(root, "top.txt")))
	show("file odd", itemsMenu(t, filepath.Join(in2, "a % b.txt")))
	show("dir in", itemsMenu(t, in))
	show("dir in sub", itemsMenu(t, filepath.Join(in, "sub")))
	show("dir out", itemsMenu(t, out))
	show("two files in", itemsMenu(t, filepath.Join(in, "f.txt"), filepath.Join(in, "g.txt")))
	show("in + out dirs", itemsMenu(t, in, out))
	show("bg in", backgroundMenu(t, in))
	show("bg in sub", backgroundMenu(t, filepath.Join(in, "sub")))
	show("bg out", backgroundMenu(t, out))
	show("bg root", backgroundMenu(t, root))
	show("bg odd", backgroundMenu(t, in2))
	show("bg drive", backgroundMenu(t, `C:\`))
}

func deleteTree(t *testing.T, path string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return
	}
	subs, _ := k.ReadSubKeyNames(-1)
	k.Close()
	for _, s := range subs {
		deleteTree(t, path+`\`+s)
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
		t.Error(err)
	}
}

func longPath(t *testing.T, p string) string {
	short, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(short, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		t.Fatal(err)
	}
	return windows.UTF16ToString(buf[:n])
}
