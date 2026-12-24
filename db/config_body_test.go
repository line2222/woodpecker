package db

import "testing"

// TestProfileBodyRoundTrip pins the custom request body (agent.Config.Body) through
// the whole read/write surface: the INSERT, both column lists (list vs keyed
// loads), and both UPDATE branches. A miscounted column list silently shifts every
// later Scan target, so this is the test that catches it.
func TestProfileBodyRoundTrip(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	// Close via Cleanup, registered FIRST so it runs LAST: cleanups are LIFO, and a
	// plain `defer d.Close()` would fire before them — the row-deleting cleanups
	// would then run against a closed pool and silently leave test rows behind.
	t.Cleanup(func() { d.Close() })

	const body = `{"top_k":40,"enable_thinking":false}`
	id, err := d.SaveProfile(&LLMProfile{
		Name: "t-body", Format: "openai", Model: "m", APIKey: "k", Body: body,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Exec(`DELETE FROM llm_profiles WHERE id=$1`, id) })

	// Keyed single-row load (profileColsKey).
	p, err := d.ProfileByID(id)
	if err != nil || p == nil {
		t.Fatalf("ProfileByID: %v, p=%v", err, p)
	}
	if p.Body != body {
		t.Fatalf("keyed load: body=%q want %q", p.Body, body)
	}

	// List load (profileCols — the hint variant, a separate column list).
	ps, err := d.ListProfiles()
	if err != nil {
		t.Fatal(err)
	}
	var found *LLMProfile
	for _, x := range ps {
		if x.ID == id {
			found = x
		}
	}
	if found == nil {
		t.Fatal("profile missing from ListProfiles")
	}
	if found.Body != body {
		t.Fatalf("list load: body=%q want %q", found.Body, body)
	}

	// Blank key → the "keep existing key" UPDATE branch, which has its own column
	// list and is the easiest one to forget.
	p.APIKey = ""
	p.Body = `{"temperature":0.2}`
	if _, err := d.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	after, err := d.ProfileByID(id)
	if err != nil || after == nil {
		t.Fatalf("reload: %v", err)
	}
	if after.Body != p.Body {
		t.Fatalf("after update: body=%q want %q", after.Body, p.Body)
	}

	// Keyed UPDATE branch: an empty body must clear the column, not keep the old
	// overlay (the UI's "留空 = 不注入" depends on it).
	after.APIKey = "k2"
	after.Body = ""
	if _, err := d.SaveProfile(after); err != nil {
		t.Fatal(err)
	}
	final, err := d.ProfileByID(id)
	if err != nil || final == nil {
		t.Fatalf("reload after clear: %v", err)
	}
	if final.Body != "" {
		t.Fatalf("cleared body came back as %q", final.Body)
	}
}

// A profile saved without a body must read back as "inject nothing" — the
// pre-feature behaviour old rows also get.
func TestProfileBodyDefaultsToEmpty(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })

	id, err := d.SaveProfile(&LLMProfile{Name: "t-body-default", Format: "openai", Model: "m", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Exec(`DELETE FROM llm_profiles WHERE id=$1`, id) })

	p, err := d.ProfileByID(id)
	if err != nil || p == nil {
		t.Fatalf("ProfileByID: %v", err)
	}
	if p.Body != "" {
		t.Fatalf("default body=%q want empty", p.Body)
	}
}
