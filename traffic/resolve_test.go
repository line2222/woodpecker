package traffic

import (
	"testing"
	"time"
)

func TestResolveStepsFindsRecordedExchange(t *testing.T) {
	dir := t.TempDir()
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	now := time.Now().Unix()
	_, err = tr.db.Exec(`INSERT INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		"ex-1", now, "example.com", "POST", "/api/login", "http://example.com/api/login", 200, "application/json", 10, 20, "example.com/api/login/POST/ex-1")
	if err != nil {
		t.Fatal(err)
	}
	ids := tr.ResolveSteps(now-60, now+60, []StepRef{{
		Request:  "POST /api/login HTTP/1.1\nHost: example.com\nContent-Type: application/json\n\n{\"u\":\"test\"}",
		Response: "HTTP/1.1 200 OK\n\n{\"ok\":true}",
	}})
	if len(ids) != 1 || ids[0] != "ex-1" {
		t.Fatalf("resolved ids = %v, want [ex-1]", ids)
	}
}
