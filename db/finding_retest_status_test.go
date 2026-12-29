package db

import "testing"

func TestRetestStatusFollowsVerdict(t *testing.T) {
	cases := []struct {
		name       string
		verdict    string
		terminal   string
		wantStatus string
	}{
		{"fixed", "fixed", "completed", FindingRetestFixed},
		{"reproduced", "reproduced", "completed", FindingRetestUnfixed},
		{"inconclusive", "inconclusive", "completed", FindingRetestUnretested},
		{"aborted", "fixed", "stopped", FindingRetestUnretested},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, fid := retestDB(t)
			r, c, _, err := d.CreateFindingRetest(t.Context(), fid, "status check")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.StartFindingRetest(t.Context(), r.ID); err != nil {
				t.Fatal(err)
			}
			if err := d.RecordFindingRetestResult(t.Context(), c.ID, tc.verdict, "summary", "proof"); err != nil {
				t.Fatal(err)
			}
			if err := d.FinishFindingRetest(r.ID, tc.terminal, ""); err != nil {
				t.Fatal(err)
			}
			f, err := d.GetFinding(fid)
			if err != nil {
				t.Fatal(err)
			}
			if f.RetestStatus != tc.wantStatus {
				t.Fatalf("retest_status=%q want %q", f.RetestStatus, tc.wantStatus)
			}
		})
	}
}
