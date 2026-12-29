// Package update finds a newer CloudFerry release and installs it (FR-48).
package update

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
)

// Version is a release version. A release candidate has Pre set.
type Version struct {
	Major, Minor, Patch, RC int
	Pre                     bool
}

// The last group is the RPM release number ("1.2.0-1", "1.2.0-1.fc45"). Anything else, such as
// a git describe version of a source build, does not match.
var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-rc(\d+)|-\d+(?:\.(?:fc|el)\d+)?)?$`)

// ParseVersion reads "1.2.0" or "1.2.0-rc1", with or without a leading "v".
func ParseVersion(s string) (Version, bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	v := Version{Pre: m[4] != ""}
	for i, dst := range []*int{&v.Major, &v.Minor, &v.Patch, &v.RC} {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return Version{}, false
		}
		*dst = n
	}
	return v, true
}

// Less reports whether v is older than o. A release candidate is older than its final version.
func (v Version) Less(o Version) bool {
	if c := cmp.Or(cmp.Compare(v.Major, o.Major), cmp.Compare(v.Minor, o.Minor), cmp.Compare(v.Patch, o.Patch)); c != 0 {
		return c < 0
	}
	if v.Pre != o.Pre {
		return v.Pre
	}
	return v.RC < o.RC
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre {
		s += fmt.Sprintf("-rc%d", v.RC)
	}
	return s
}
