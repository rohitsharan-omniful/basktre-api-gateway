package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGetIntDefaultWithYAMLInts(t *testing.T) {
	prev := instance
	t.Cleanup(func() { instance = prev })

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	yamlContent := `
server:
  max_body_bytes: 4194304
  security:
    rateLimit:
      qps: 100
      zero_val: 0
      negative_val: -7
      float_val: 12.9
      string_val: "not-an-int"
      overflow_val: 18446744073709551615
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	data, err := loadFile(cfgPath)
	if err != nil {
		t.Fatalf("loadFile failed: %v", err)
	}
	instance = &Config{data: data}

	tests := []struct {
		key  string
		def  int
		want int
	}{
		{"server.security.rateLimit.qps", 1, 100},
		{"server.max_body_bytes", 1, 4194304},
		{"server.security.rateLimit.zero_val", 42, 0},
		{"server.security.rateLimit.negative_val", 42, -7},
		{"server.security.rateLimit.float_val", 42, 12},
		{"server.security.rateLimit.string_val", 42, 42},
		{"server.security.rateLimit.overflow_val", 42, 42},
		{"server.security.rateLimit.missing", 55, 55},
	}

	for _, tc := range tests {
		if got := GetIntDefault(tc.key, tc.def); got != tc.want {
			t.Errorf("GetIntDefault(%q, %d) = %d, want %d", tc.key, tc.def, got, tc.want)
		}
	}

	if got := GetPositiveIntDefault("server.security.rateLimit.zero_val", 42); got != 42 {
		t.Errorf("GetPositiveIntDefault on 0 = %d, want 42", got)
	}
	if got := GetPositiveIntDefault("server.security.rateLimit.negative_val", 42); got != 42 {
		t.Errorf("GetPositiveIntDefault on -7 = %d, want 42", got)
	}
	if got := GetPositiveIntDefault("server.security.rateLimit.qps", 42); got != 100 {
		t.Errorf("GetPositiveIntDefault on 100 = %d, want 100", got)
	}

	instance = nil
	if got := GetIntDefault("server.security.rateLimit.qps", 77); got != 77 {
		t.Errorf("GetIntDefault with nil instance = %d, want 77", got)
	}
}
