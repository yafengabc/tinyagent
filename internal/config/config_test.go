package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadBOMAndMerge(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TA_HOME", home)
	data := []byte("\xEF\xBB\xBF" + `{
  "default": "opencode-go",
  "providers": {
    "opencode-go": {
      "base_url": "https://example.invalid/v1",
      "model": "custom",
      "max_tokens": 1234
    }
  }
}`)
	if err := os.WriteFile(filepath.Join(home, "config.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	p := c.Current()
	if p.Model != "custom" || p.MaxTokens != 1234 {
		t.Fatalf("provider = %+v", p)
	}
	if p.APIKeyEnv != "OPENCODE_API_KEY" {
		t.Fatalf("defaults not merged: %+v", p)
	}
	for input, want := range map[string]int{
		"64k": 65536, "128k": 131072, "256k": 262144, "512k": 524288,
		"1m": 1048576, "1024k": 1048576, "131072": 131072,
	} {
		if got := ParseContext(input); got != want {
			t.Fatalf("ParseContext(%q)=%d want %d", input, got, want)
		}
	}
}
