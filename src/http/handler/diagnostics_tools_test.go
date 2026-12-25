package handler

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestEveryDiagnosticsToolRowSaysWhereTheToolIsOrWhatItsAbsenceCosts(t *testing.T) {
	t.Run("with the PATH of this machine", expectToolRows)
	t.Run("with an empty PATH", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		expectToolRows(t)
	})
}

func expectToolRows(t *testing.T) {
	type row struct{ name, missing string }
	tools := collectTools()
	for _, group := range []struct {
		name string
		got  []DiagTool
		want []row
	}{
		{"firewall", tools.Firewall, []row{{"iptables", ""}, {"iptables-legacy", ""}, {"nft", ""}}},
		{"required", tools.Required, []row{{"tar", "required for install"}, {"curl", "required for download"}}},
		{"optional", tools.Optional, []row{
			{"jq", "config editing won't work"},
			{"sha256sum", "checksum verify skipped"},
			{"nohup", "service may stop on session close"},
			{"modprobe", "kernel modules loaded via insmod"},
			{"ipset", "needed for routing on iptables systems"},
			{"wget", "fallback downloader"},
		}},
	} {
		if len(group.got) != len(group.want) {
			t.Fatalf("%s tools: %+v, want %+v", group.name, group.got, group.want)
		}
		for i, want := range group.want {
			got := group.got[i]
			path, found := config.LookupTool(want.name)
			detail := want.missing
			if found {
				detail = path
			}
			if got.Name != want.name || got.Found != found || got.Detail != detail || (!found && got.Version != "") {
				t.Errorf("%s tool %d: %+v, want %q found %v with detail %q", group.name, i, got, want.name, found, detail)
			}
		}
	}
}
