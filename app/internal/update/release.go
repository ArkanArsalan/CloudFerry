package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
)

// ReleasesURL is the only place releases are read from.
const ReleasesURL = "https://api.github.com/repos/ArkanArsalan/CloudFerry/releases?per_page=20"

const (
	repoReleases = "https://github.com/ArkanArsalan/CloudFerry/releases/"
	sumsName     = "SHA256SUMS"
	maxAnswer    = 1 << 20
)

// filePattern is the name of the release file for each way of installing.
var filePattern = map[Kind]string{
	"deb":     "cloudferry_*_amd64.deb",
	"dnf":     "cloudferry-*.x86_64.rpm",
	"zypper":  "cloudferry-*.x86_64.rpm",
	"pacman":  "cloudferry-*-x86_64.pkg.tar.zst",
	"tarball": "cloudferry-*-linux-x86_64.tar.gz",
	kindInno:  "CloudFerry-Setup-*.exe",
}

// Release is a newer release. FileURL, FileName and Size are empty when the
// kind of installation is unknown.
type Release struct {
	Version                                  Version
	Tag, PageURL, FileURL, FileName, SumsURL string
	Size                                     int64
}

// Finder asks for the releases at URL.
type Finder struct {
	Client *http.Client
	URL    string
}

type ghRelease struct {
	Tag        string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	URL   string `json:"browser_download_url"`
	State string `json:"state"`
}

// Newer returns the highest release above cur that is complete for k, or nil
// if there is none. Pre-releases are offered only to a pre-release.
func (f Finder) Newer(ctx context.Context, cur Version, k Kind) (*Release, error) {
	list, err := f.list(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the releases: %w", err)
	}
	var best *Release
	for _, r := range list {
		v, ok := ParseVersion(r.Tag)
		if !ok || r.Draft || (!cur.Pre && (v.Pre || r.Prerelease)) || !cur.Less(v) {
			continue
		}
		if best != nil && !best.Version.Less(v) {
			continue
		}
		if rel, ok := usable(r, v, k); ok {
			best = &rel
		}
	}
	return best, nil
}

// usable reports false for a release that lacks a file, for example because
// its packages are still being uploaded.
func usable(r ghRelease, v Version, k Kind) (Release, bool) {
	rel := Release{Version: v, Tag: r.Tag, PageURL: repoReleases + "tag/" + r.Tag}
	prefix := repoReleases + "download/" + r.Tag + "/"
	for _, a := range r.Assets {
		// The URL must be exactly the expected one, and the name is later used as a file name.
		if a.State != "uploaded" || strings.ContainsAny(a.Name, `/\?#%`) || a.URL != prefix+a.Name {
			continue
		}
		if a.Name == sumsName {
			rel.SumsURL = a.URL
		} else if ok, _ := path.Match(filePattern[k], a.Name); ok {
			rel.FileURL, rel.FileName, rel.Size = a.URL, a.Name, a.Size
		}
	}
	return rel, rel.SumsURL != "" && (k == "" || rel.FileURL != "")
}

func (f Finder) list(ctx context.Context) ([]ghRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CloudFerry")
	resp, err := httpsRedirects(f.Client).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxAnswer {
		return nil, errors.New("answer is larger than 1 MB")
	}
	var list []ghRelease
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// httpsRedirects returns a copy of c that follows redirects only to HTTPS.
func httpsRedirects(c *http.Client) *http.Client {
	safe := *c
	safe.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errors.New("redirect to an address that is not HTTPS")
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &safe
}
