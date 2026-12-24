package server

import (
	"strings"
	"testing"
)

func TestClassifyUnauthEndpoint(t *testing.T) {
	cases := []struct {
		name   string
		url    string
		status int
		ct     string
		body   string
		want   bool
	}{
		{"json 200", "https://api.example.com/api/users", 200, "application/json", `{"data":[{"id":1,"name":"a"}]}`, true},
		{"json 401", "https://api.example.com/api/users", 200, "application/json", `{"code":401,"msg":"请先登录"}`, false},
		{"json code 403", "https://api.example.com/api/users", 200, "application/json", `{"status":403}`, false},
		{"session invalid", "https://api.example.com/api/users", 200, "text/plain", `{"SESSION_INVALID":"true"}`, false},
		{"server error code", "https://api.example.com/api/users", 200, "application/json", `{"code":500,"data":null,"msg":"系统异常，请联系管理员处理"}`, false},
		{"invalid token", "https://api.example.com/api/userInfo", 200, "application/json", `{"code":500001,"message":"令牌不合法","success":false}`, false},
		{"captcha", "https://api.example.com/user/v1/kaptcha/imageCode", 200, "application/json", `{"msgCode":"SUCCESS","msg":"成功","resp":[{"img":"/9j/"}]}`, false},
		{"login endpoint", "https://api.example.com/auth/login", 200, "application/json", `{"token":"x"}`, false},
		{"http 403", "https://api.example.com/api/users", 403, "application/json", `{"data":[]}`, false},
		{"html login", "https://api.example.com/api/x", 200, "text/html", `<html><title>登录</title></html>`, false},
		{"empty", "https://api.example.com/api/x", 200, "application/json", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, _ := classifyUnauthEndpoint(c.url, c.status, c.ct, []byte(c.body))
			if got != c.want {
				t.Fatalf("classifyUnauthEndpoint() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestRenderedLooksLogin(t *testing.T) {
	cases := []struct {
		name string
		dom  string
		text string
		want bool
	}{
		{"password input", `<input type="password" name="pwd">`, "系统", true},
		{"login container", `<div class="login-container">x</div>`, "系统", true},
		{"text begins login", "", "登录 | 活动管理平台 欢迎回来", true},
		{"welcome back", "", "管理平台 欢迎回来", true},
		{"dashboard with logout", "", "控制台 用户管理 订单管理 退出登录", false},
		{"plain content", "", "用户列表 张三 13800138000", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := renderedLooksLogin(c.dom, c.text); got != c.want {
				t.Fatalf("renderedLooksLogin() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestClassifyUnauthPage(t *testing.T) {
	body := []byte(`<!doctype html><html><head><title>用户管理后台</title></head><body>` +
		`<nav>首页 用户管理 订单管理 系统设置 权限配置</nav>` +
		`<table><tr><td>用户列表</td><td>张三</td><td>13800138000</td></tr></table></body></html>`)
	login := []byte(`<!doctype html><html><head><title>登录</title></head><body>` +
		`<form><input type="password" name="pwd"></form></body></html>`)
	spa := []byte(`<!doctype html><html><head><title>活动管理平台</title>` +
		`<script type="module" src="/static/js/index.js"></script></head>` +
		`<body><div id="app"><div class="loader"></div></div></body></html>`)
	spa = append(spa, []byte("<!--"+strings.Repeat("x", 300)+"-->")...)
	long := append(append([]byte{}, body...), make([]byte, 300)...)
	longLogin := append(append([]byte{}, login...), make([]byte, 300)...)
	public := []byte(`<!doctype html><html><head><title>某某汽车官网</title></head><body>` +
		`<div>欢迎访问某某汽车官方网站，了解车型、价格、门店与最新活动信息。</div></body></html>`)
	cases := []struct {
		name     string
		url      string
		status   int
		ct       string
		body     []byte
		want     bool
		wantConf string
	}{
		{"admin page", "https://example.com/admin/index", 200, "text/html", long, true, "high"},
		{"public home", "https://example.com/", 200, "text/html", public, false, ""},
		{"login page", "https://example.com/admin/login", 200, "text/html", longLogin, false, ""},
		{"login title", "https://example.com/user", 200, "text/html", longLogin, false, ""},
		{"spa shell", "https://example.com/admin", 200, "text/html", spa, true, "suspected"},
		{"403", "https://example.com/admin", 403, "text/html", long, false, ""},
		{"json", "https://example.com/admin", 200, "application/json", []byte(`{"ok":true}`), false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, _, conf := classifyUnauthPage(c.url, c.status, c.ct, c.body)
			if got != c.want {
				t.Fatalf("classifyUnauthPage() = %v, want %v", got, c.want)
			}
			if conf != c.wantConf {
				t.Fatalf("classifyUnauthPage() confidence = %q, want %q", conf, c.wantConf)
			}
		})
	}
}
