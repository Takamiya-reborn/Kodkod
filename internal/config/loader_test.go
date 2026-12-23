package config

import "testing"

func TestParseMainSettings(t *testing.T) {
	const content = `{
	// 注释行
	"FastGithub": {
		"HttpProxyPort": 38457,
		"DomainConfigs": {
			"*.fastgithub.com": {
				"TlsSni": false
			}
		}
	}
}`
	options := &Options{}
	mergeInto(options, []byte(content), "")
	if len(options.DomainConfigs) != 1 {
		t.Fatalf("got %d domains", len(options.DomainConfigs))
	}
	if options.DomainConfigs[0].Group != "" {
		t.Fatalf("group = %q, want empty", options.DomainConfigs[0].Group)
	}
}

func TestDomainGroups(t *testing.T) {
	options := &Options{}
	mergeInto(options, []byte(`{"FastGithub":{"DomainConfigs":{"*.a.com":{"TlsSni":false}}}}`), "github")
	mergeInto(options, []byte(`{"FastGithub":{"DomainConfigs":{"*.b.com":{"TlsSni":false},"*.c.com":{"TlsSni":false}}}}`), "steam")
	cfg := options.Build()
	groups := cfg.GetDomainGroups()
	if len(groups) != 2 {
		t.Fatalf("got %d groups, want 2", len(groups))
	}
	if groups[0].Name != "github" || groups[0].Count != 1 {
		t.Fatalf("github group = %+v", groups[0])
	}
	if groups[1].Name != "steam" || groups[1].Count != 2 {
		t.Fatalf("steam group = %+v", groups[1])
	}
}
