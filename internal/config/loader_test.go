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
	mergeInto(options, []byte(content))
	if len(options.DomainConfigs) != 1 {
		t.Fatalf("got %d domains", len(options.DomainConfigs))
	}
}
