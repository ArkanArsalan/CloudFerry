package provider

import (
	"reflect"
	"testing"
)

func TestRegistry(t *testing.T) {
	if got := Names(); !reflect.DeepEqual(got, []string{"icloud", "rclone"}) {
		t.Fatalf("Names = %v", got)
	}
	ic, ok := Get("icloud")
	if !ok || ic.Name() != "icloud" || ic.Dest("icloud", "CF") != "icloud:CF" || ic.WebURL("CF") == "" || ic.AuthHelp() == "" {
		t.Fatalf("icloud provider wrong: %v %v", ic, ok)
	}
	g, ok := Get("rclone")
	if !ok || g.WebURL("x") != "" || g.Dest("r", "") != "r:" {
		t.Fatalf("rclone provider wrong")
	}
	if _, ok := Get("nope"); ok {
		t.Fatal("unknown provider found")
	}
}
