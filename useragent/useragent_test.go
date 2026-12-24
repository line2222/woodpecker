package useragent

import "testing"

func TestDefaultLooksLikeBrowser(t *testing.T) {
	got := Get()
	if got != Default {
		t.Fatalf("Get()=%q want default", got)
	}
	if !contains(got, "Mozilla/5.0") {
		t.Fatalf("default UA should look like a browser: %q", got)
	}
}

func TestEnvOverride(t *testing.T) {
	t.Setenv("ARTEX_USER_AGENT", "  custom-ua/1.0  ")
	if got := Get(); got != "custom-ua/1.0" {
		t.Fatalf("Get()=%q want trimmed env override", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
