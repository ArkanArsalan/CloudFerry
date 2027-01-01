package update

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const downloads = "https://github.com/ArkanArsalan/CloudFerry/releases/download/"

func asset(tag, name string) ghAsset {
	return ghAsset{Name: name, Size: 42, URL: downloads + tag + "/" + name, State: "uploaded"}
}

// rel is a complete release with the file names of the release workflow.
func rel(version string) ghRelease {
	tag := "v" + version
	return ghRelease{
		Tag:        tag,
		Prerelease: strings.Contains(version, "-"),
		Assets: []ghAsset{
			asset(tag, "cloudferry_"+version+"_amd64.deb"),
			asset(tag, "cloudferry-"+version+"-1.x86_64.rpm"),
			asset(tag, "cloudferry-"+version+"-1-x86_64.pkg.tar.zst"),
			asset(tag, "cloudferry-"+version+"-linux-x86_64.tar.gz"),
			asset(tag, "SHA256SUMS"),
			asset(tag, "CloudFerry-Setup-"+version+".exe"),
		},
	}
}

func serve(t *testing.T, h http.HandlerFunc) Finder {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return Finder{Client: s.Client(), URL: s.URL}
}

func releases(t *testing.T, list ...ghRelease) Finder {
	t.Helper()
	return serve(t, func(w http.ResponseWriter, r *http.Request) {
		if ua := r.UserAgent(); ua != "CloudFerry" {
			t.Errorf("User-Agent = %q", ua)
		}
		json.NewEncoder(w).Encode(list)
	})
}

func newer(t *testing.T, f Finder, cur string, k Kind) *Release {
	t.Helper()
	v, ok := ParseVersion(cur)
	if !ok {
		t.Fatalf("bad version %q", cur)
	}
	got, err := f.Newer(context.Background(), v, k)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func tagOf(r *Release) string {
	if r == nil {
		return ""
	}
	return r.Tag
}

func TestNewer(t *testing.T) {
	draft := rel("3.0.0")
	draft.Draft = true
	flagged := rel("1.5.0")
	flagged.Prerelease = true
	unflagged := rel("1.6.0-rc1")
	unflagged.Prerelease = false
	odd := rel("9.0.0")
	odd.Tag = "nightly"

	tests := []struct {
		name, cur, want string
		list            []ghRelease
	}{
		{"highest wins", "1.0.0", "v1.3.0", []ghRelease{rel("1.1.0"), rel("1.3.0"), rel("1.2.0")}},
		{"same is not newer", "1.3.0", "", []ghRelease{rel("1.3.0"), rel("1.2.0")}},
		{"drafts ignored", "1.0.0", "v1.1.0", []ghRelease{draft, rel("1.1.0")}},
		{"final gets only finals", "1.0.0", "v1.1.0", []ghRelease{rel("1.2.0-rc1"), flagged, unflagged, rel("1.1.0")}},
		{"pre gets pre", "1.2.0-rc1", "v1.2.0-rc2", []ghRelease{rel("1.2.0-rc2"), rel("1.2.0-rc1")}},
		{"pre gets final", "1.2.0-rc2", "v1.2.0", []ghRelease{rel("1.2.0"), rel("1.2.0-rc3")}},
		{"other tags ignored", "1.0.0", "", []ghRelease{odd}},
		{"empty list", "1.0.0", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tagOf(newer(t, releases(t, tt.list...), tt.cur, "deb")); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewerFilePerKind(t *testing.T) {
	for _, version := range []string{"1.0.0", "1.2.0-rc1"} {
		f := releases(t, rel(version))
		for kind, name := range map[Kind]string{
			"deb":     "cloudferry_" + version + "_amd64.deb",
			"dnf":     "cloudferry-" + version + "-1.x86_64.rpm",
			"zypper":  "cloudferry-" + version + "-1.x86_64.rpm",
			"pacman":  "cloudferry-" + version + "-1-x86_64.pkg.tar.zst",
			"tarball": "cloudferry-" + version + "-linux-x86_64.tar.gz",
			"inno":    "CloudFerry-Setup-" + version + ".exe",
			"":        "",
		} {
			got := newer(t, f, "0.9.0-rc1", kind)
			if got == nil {
				t.Fatalf("%s %q: no release", version, kind)
			}
			v, _ := ParseVersion(version)
			want := Release{
				Version: v,
				Tag:     "v" + version,
				PageURL: "https://github.com/ArkanArsalan/CloudFerry/releases/tag/v" + version,
				SumsURL: downloads + "v" + version + "/SHA256SUMS",
			}
			if name != "" {
				want.FileName, want.Size = name, 42
				want.FileURL = downloads + "v" + version + "/" + name
			}
			if *got != want {
				t.Errorf("%s %q:\n got %+v\nwant %+v", version, kind, *got, want)
			}
		}
	}
}

func TestNewerSkipsUnusableReleases(t *testing.T) {
	// Assets of rel(): 0 is the .deb, 4 is SHA256SUMS.
	tests := map[string]func(*ghRelease){
		"no sums":            func(r *ghRelease) { r.Assets = r.Assets[:4] },
		"sums uploading":     func(r *ghRelease) { r.Assets[4].State = "starter" },
		"no file":            func(r *ghRelease) { r.Assets = r.Assets[1:] },
		"file uploading":     func(r *ghRelease) { r.Assets[0].State = "starter" },
		"slash in name":      func(r *ghRelease) { r.Assets[0] = asset(r.Tag, "cloudferry_/x_amd64.deb") },
		"query in name":      func(r *ghRelease) { r.Assets[0] = asset(r.Tag, "cloudferry_?_amd64.deb") },
		"other host":         func(r *ghRelease) { r.Assets[0].URL = "https://example.com/" + r.Assets[0].Name },
		"plain http":         func(r *ghRelease) { r.Assets[0].URL = "http" + strings.TrimPrefix(r.Assets[0].URL, "https") },
		"other tag":          func(r *ghRelease) { r.Assets[0].URL = downloads + "v0.1.0/" + r.Assets[0].Name },
		"dot segments":       func(r *ghRelease) { r.Assets[0].URL = downloads + r.Tag + "/../../x/" + r.Assets[0].Name },
		"sums on other host": func(r *ghRelease) { r.Assets[4].URL = "https://example.com/SHA256SUMS" },
	}
	for name, spoil := range tests {
		t.Run(name, func(t *testing.T) {
			bad := rel("1.3.0")
			spoil(&bad)
			if got := tagOf(newer(t, releases(t, bad, rel("1.1.0")), "1.0.0", "deb")); got != "v1.1.0" {
				t.Errorf("got %q, want v1.1.0", got)
			}
		})
	}
}

func TestNewerErrors(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	body := func(s string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, s) }
	}
	tests := map[string]struct {
		h     http.HandlerFunc
		cause string
	}{
		"403":      {status(403), "403"},
		"500":      {status(500), "500"},
		"broken":   {body(`[{"tag_name":`), "unexpected end"},
		"too big":  {body("[]" + strings.Repeat(" ", 1<<20)), "larger than"},
		"insecure": {func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://example.invalid/", 302) }, "HTTPS"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := serve(t, tt.h).Newer(context.Background(), Version{Major: 1}, "deb")
			if got != nil || err == nil || !strings.Contains(err.Error(), tt.cause) {
				t.Errorf("got %v, %v; want error with %q", got, err, tt.cause)
			}
		})
	}
}

func TestNewerAcceptsOneMegabyte(t *testing.T) {
	f := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "[]"+strings.Repeat(" ", 1<<20-2))
	})
	if _, err := f.Newer(context.Background(), Version{}, "deb"); err != nil {
		t.Fatal(err)
	}
}
