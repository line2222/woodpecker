package server

import (
	"encoding/json"
	"testing"

	"github.com/line2222/woodpecker/db"
)

func TestDeriveFindingLocationMatchesAssetPath(t *testing.T) {
	repro := json.RawMessage(`{"entry_point":"POST /smartdata-dashboard/api/completionsRecord/recordAdd"}`)
	assets := []*db.Asset{
		{ID: 1, Type: "domain", Domain: "smartdata.liby.com.cn"},
		{ID: 2, Type: "endpoint", URL: "https://smartdata.liby.com.cn/smartdata-dashboard/api/completionsRecord/list"},
		{ID: 3, Type: "endpoint", URL: "https://smartdata.liby.com.cn/smartdata-dashboard/api/completionsRecord/recordAdd"},
	}
	fdb := &db.DBFinding{Summary: "recordAdd 未鉴权", Evidence: "POST /api/completionsRecord/recordAdd"}
	target, exact := deriveFindingLocation("recordAdd 未鉴权", fdb.Evidence, repro, fdb, assets)
	if target != "smartdata.liby.com.cn" {
		t.Fatalf("target=%q", target)
	}
	if exact != "https://smartdata.liby.com.cn/smartdata-dashboard/api/completionsRecord/recordAdd" {
		t.Fatalf("exact=%q", exact)
	}
}

func TestDeriveFindingLocationURLFallback(t *testing.T) {
	fdb := &db.DBFinding{Report: "受影响范围\n主机 https://foo.example.com\n接口 POST /v1/login"}
	target, exact := deriveFindingLocation("登录接口问题", "无", nil, fdb, nil)
	if exact != "https://foo.example.com" || target != "foo.example.com" {
		t.Fatalf("got target=%q exact=%q", target, exact)
	}
	// 只有域名资产时也应给出可用地址
	target2, exact2 := deriveFindingLocation("x", "", nil, nil, []*db.Asset{{Type: "subdomain", Domain: "bar.example.com"}})
	if target2 != "bar.example.com" || exact2 != "https://bar.example.com" {
		t.Fatalf("got target2=%q exact2=%q", target2, exact2)
	}
}
