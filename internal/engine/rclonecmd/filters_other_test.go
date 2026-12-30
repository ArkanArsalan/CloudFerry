//go:build !windows

package rclonecmd

import "testing"

// systemLines are the lines this system adds to every filters file.
const systemLines = ""

// Byte for byte what CloudFerry 1.0 writes: a changed filters file would force
// a new link of every pair.
func TestFiltersContentIsUnchanged(t *testing.T) {
	got, err := FiltersContent([]string{".~lock.*", "~$*", "[Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]"})
	if err != nil {
		t.Fatal(err)
	}
	want := "+ .cloudferry-marker\n- .~lock.*\n- .~lock.*/**\n- ~$*\n- ~$*/**\n" +
		"- [Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]\n- [Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]/**\n"
	if string(got) != want {
		t.Fatalf("content:\n%q", got)
	}
}
