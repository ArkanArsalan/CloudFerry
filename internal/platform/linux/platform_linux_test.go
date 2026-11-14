package linux

import (
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDirs(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    platform.Dirs
		wantErr bool
	}{
		{
			name: "all unset uses defaults",
			env:  map[string]string{"HOME": "/home/u"},
			want: platform.Dirs{Home: "/home/u", Config: "/home/u/.config/cloudferry", State: "/home/u/.local/state/cloudferry",
				Data: "/home/u/.local/share/cloudferry", Runtime: "/home/u/.local/state/cloudferry/run"},
		},
		{
			name: "all set",
			env: map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "/c", "XDG_STATE_HOME": "/s",
				"XDG_DATA_HOME": "/d", "XDG_RUNTIME_DIR": "/run/user/1000"},
			want: platform.Dirs{Home: "/home/u", Config: "/c/cloudferry", State: "/s/cloudferry",
				Data: "/d/cloudferry", Runtime: "/run/user/1000/cloudferry"},
		},
		{
			name: "relative values ignored",
			env: map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "rel", "XDG_STATE_HOME": "./x",
				"XDG_DATA_HOME": "y/z", "XDG_RUNTIME_DIR": "run"},
			want: platform.Dirs{Home: "/home/u", Config: "/home/u/.config/cloudferry", State: "/home/u/.local/state/cloudferry",
				Data: "/home/u/.local/share/cloudferry", Runtime: "/home/u/.local/state/cloudferry/run"},
		},
		{name: "missing HOME", env: map[string]string{}, wantErr: true},
		{name: "relative HOME", env: map[string]string{"HOME": "home/u"}, wantErr: true},
		{name: "missing HOME even with XDG set", env: map[string]string{"XDG_CONFIG_HOME": "/c"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Dirs(env(tt.env))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}
