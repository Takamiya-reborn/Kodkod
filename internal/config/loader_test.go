package config

import (
	"strings"
	"testing"
)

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

func TestEmbeddedConfigGroups(t *testing.T) {
	options, err := Load(AppFS())
	if err != nil {
		t.Fatalf("load embedded: %v", err)
	}
	cfg := options.Build()
	names := make(map[string]int)
	for _, group := range cfg.GetDomainGroups() {
		names[group.Name] = group.Count
	}
	for _, want := range []string{"steam", "onedrive"} {
		if names[want] == 0 {
			t.Fatalf("group %q missing or empty, got %v", want, names)
		}
	}
	if !cfg.IsMatch("my.files.1drv.com") || !cfg.IsMatch("api.onedrive.com") {
		t.Fatalf("onedrive domains not matched")
	}
	// onedrive不写hosts: 客户端走系统代理, hosts接管只留给绕代理的客户端(steam)
	for _, domain := range cfg.ClientHostsDomains() {
		if strings.HasSuffix(domain, "1drv.com") || strings.HasSuffix(domain, "microsoftpersonalcontent.com") {
			t.Fatalf("onedrive domain %q should not take over hosts", domain)
		}
	}
}
