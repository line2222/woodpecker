package traffic

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestImportHAR(t *testing.T) {
	dir := t.TempDir()
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	b64 := base64.StdEncoding.EncodeToString([]byte(`{"code":0,"secret":"har-import-sentinel"}`))
	har := `{"log":{"version":"1.2","entries":[
		{
			"startedDateTime":"2026-12-30T10:00:00.000Z",
			"request":{"method":"GET","url":"https://api.example.com/api/user/list?page=1","httpVersion":"HTTP/1.1","headers":[{"name":"Authorization","value":"Bearer tok123"}]},
			"response":{"status":200,"statusText":"OK","httpVersion":"HTTP/1.1","headers":[{"name":"Content-Type","value":"application/json"}],"content":{"size":42,"mimeType":"application/json","text":"{\"data\":[]}"}}
		},
		{
			"startedDateTime":"2026-12-30T10:00:01.000Z",
			"request":{"method":"POST","url":"https://pay.example.com/api/order/create","httpVersion":"HTTP/2","headers":[{"name":"Content-Type","value":"application/json"}],"postData":{"mimeType":"application/json","text":"{\"id\":1}"}},
			"response":{"status":201,"statusText":"Created","httpVersion":"HTTP/2","headers":[{"name":"Content-Type","value":"application/json"}],"content":{"size":44,"mimeType":"application/json","text":"` + b64 + `","encoding":"base64"}}
		},
		{
			"request":{"method":"GET","url":"wss://socket.example.com/ws"},
			"response":{"status":101,"headers":[],"content":{}}
		}
	]}}`

	res, err := tr.ImportHAR(strings.NewReader(har))
	if err != nil {
		t.Fatalf("ImportHAR: %v", err)
	}
	if res.Total != 3 || res.Imported != 2 || res.Skipped != 1 {
		t.Fatalf("result = %+v, want total=3 imported=2 skipped=1", res)
	}

	rows, err := tr.db.Query(`SELECT id,host,method,url,status,content_type FROM exchanges ORDER BY ts`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	n := 0
	for rows.Next() {
		var id, host, method, u, ct string
		var status int
		if err := rows.Scan(&id, &host, &method, &u, &status, &ct); err != nil {
			t.Fatal(err)
		}
		n++
		ids = append(ids, id)
		if n == 1 {
			if host != "api.example.com" || method != "GET" || status != 200 || ct != "application/json" {
				t.Fatalf("row1 = %s %s %d %s", host, method, status, ct)
			}
		}
		if n == 2 {
			if host != "pay.example.com" || method != "POST" || status != 201 {
				t.Fatalf("row2 = %s %s %d", host, method, status)
			}
		}
	}
	if n != 2 {
		t.Fatalf("stored rows = %d, want 2", n)
	}

	// base64 response body must be decoded when stored.
	_, resp, err := tr.Get(ids[1])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp, "har-import-sentinel") {
		t.Fatalf("decoded response body missing sentinel: %q", resp)
	}
	req, _, err := tr.Get(ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(req, "Authorization: Bearer tok123") {
		t.Fatalf("request headers missing: %q", req)
	}

	// imported bodies should be searchable through the FTS index.
	got, _, err := tr.Page("", "", "", TrafficFilter{Body: "sentinel"}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != ids[1] {
		t.Fatalf("body search = %+v, want one match for %s", got, ids[1])
	}
}

func TestImportHARInvalid(t *testing.T) {
	dir := t.TempDir()
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if _, err := tr.ImportHAR(strings.NewReader("not json")); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	if _, err := tr.ImportHAR(strings.NewReader(`{"log":{"entries":[]}}`)); err == nil {
		t.Fatal("expected error for empty entries")
	}
}
