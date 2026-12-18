package platform

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGitHubProxyValidation(t *testing.T) {
	for _, tc := range []struct{ mode, url, want string }{
		{"prefix", "https://Mirror.Example/git/", "https://mirror.example/git"},
		{"forward", "http://proxy.example:7890/", "http://proxy.example:7890"},
		{"forward", "socks5h://[2001:db8::1]:1080", "socks5h://[2001:db8::1]:1080"},
		{"forward", "https://proxy.example", "https://proxy.example"},
		{"prefix", "http://example.com", ""},
		{"prefix", "https://example.com/https://github.com/other/repo", ""},
		{"prefix", "https://example.com/../git", ""},
		{"prefix", "https://example.com/%0a", ""},
		{"prefix", "https://example.com/a b", ""},
		{"prefix", "https://example.com/$(id)", ""},
		{"prefix", "https://example.com:0", ""},
		{"prefix", "https://example.com:65536", ""},
		{"prefix", "https://example.com/" + strings.Repeat("a", 385), ""},
		{"forward", "https://example.com/path", ""},
		{"forward", "https://user:password@example.com", ""},
		{"forward", "https://proxy.example?token=secret", ""},
		{"forward", "https://proxy.example#fragment", ""},
		{"forward", "http://example.com\n-c", ""},
		{"forward", "file:///tmp/proxy", ""},
		{"forward", "", ""},
		{"other", "https://example.com", ""},
	} {
		g := githubProxy{tc.mode, tc.url}
		err := g.validate()
		if (err == nil) != (tc.want != "") || err == nil && g.URL != tc.want {
			t.Errorf("%q %q => %q, err=%v", tc.mode, tc.url, g.URL, err)
		}
	}
}

func TestGitHubProxyJobs(t *testing.T) {
	a := testApp(t)
	cookie, secret := ownerFixture(t, a)
	codes := freshCodes(t, a, cookie, secret)
	post := func(action string, body object) *httptest.ResponseRecorder {
		return request(a, "POST", "/api/updates"+action, body, "", cookie)
	}
	get := func() updatePlan {
		t.Helper()
		return parse[struct{ Plan updatePlan }](t, request(a, "GET", "/api/updates", nil, "", cookie)).Plan
	}
	worker := a.updateWorker()
	call := func(method, path string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		worker.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	save := func(mode, url, code string) *httptest.ResponseRecorder {
		return post("/proxy", object{"enabled": mode != "", "mode": mode, "url": url, "code": code})
	}
	const endpoint = "http://proxy.example:7890"
	if _, err := a.setGitHubProxy(nil, nil, principal{Role: "operator"}); err != denied {
		t.Fatal("non-owner")
	}
	if request(a, "POST", "/api/updates/proxy", object{}, "").Code != 401 || post("/proxy", object{}).Code != 400 ||
		save("forward", endpoint, "").Code != 400 || save("forward", "https://user:secret@example.com", codes[0]).Code != 400 {
		t.Fatal("missing validation or authorization")
	}
	parse[object](t, save("forward", endpoint, codes[0]))
	if p := get(); p.Enabled || p.GitHubProxy == nil || p.GitHubProxy.URL != endpoint {
		t.Fatal(p)
	}
	call("POST", "/poll", 204)
	parse[object](t, post("", object{"enabled": true, "time": "03:15", "code": codes[1]}))
	parse[object](t, post("/check", object{}))
	p := get()
	if save("", "", codes[2]).Code != 409 {
		t.Fatal("changed proxy during queued job")
	}
	call("GET", "/github-proxy/"+p.Job, 403)
	if call("POST", "/poll", 200) != p.Job+" check" {
		t.Fatal("changed job wire format")
	}
	if save("", "", codes[2]).Code != 409 {
		t.Fatal("changed proxy during running job")
	}
	if request(a, "GET", "/github-proxy/"+p.Job, nil, "").Code == 200 {
		t.Fatal("worker endpoint exposed")
	}
	call("GET", "/github-proxy/wrong", 403)
	if call("GET", "/github-proxy/"+p.Job, 200) != "forward "+endpoint {
		t.Fatal("wrong proxy for check")
	}
	rev := strings.Repeat("b", 40)
	release := "/v1.12/" + rev + "/available"
	call("POST", "/release/"+p.Job+release, 204)
	call("GET", "/github-proxy/"+p.Job, 403)
	call("POST", "/result/"+p.Job+"/checked", 204)
	parse[object](t, save("prefix", "https://mirror.example/", codes[2]))
	if got := get(); !got.Enabled || got.Next != p.Next || got.Result == "available" || got.Revision != "" || got.GitHubProxy.URL != "https://mirror.example" {
		t.Fatal(got)
	}
	upgrade := object{"tag": "v1.12", "revision": rev, "code": codes[3]}
	if post("/upgrade", upgrade).Code != 400 {
		t.Fatal("stale release still authorized")
	}
	parse[object](t, post("/check", object{}))
	job := get().Job
	call("POST", "/poll", 200)
	call("POST", "/release/"+job+release, 204)
	call("POST", "/result/"+job+"/checked", 204)
	parse[object](t, post("/upgrade", upgrade))
	job = get().Job
	call("POST", "/poll", 200)
	if call("GET", "/github-proxy/"+job, 200) != "prefix https://mirror.example" {
		t.Fatal("upgrade ignored proxy")
	}
	call("POST", "/result/"+job+"/failed", 204)
	_, err := a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.next',?) WHERE name='docker-updates'", time.Now().Unix())
	must(t, err)
	job = call("POST", "/poll", 200)
	if call("GET", "/github-proxy/"+job, 200) != "prefix https://mirror.example" {
		t.Fatal("scheduled job ignored proxy")
	}
	call("POST", "/result/"+job+"/failed", 204)
	parse[object](t, save("", "", codes[4]))
	if get().GitHubProxy != nil {
		t.Fatal("proxy not cleared")
	}
	parse[object](t, post("/check", object{}))
	job = get().Job
	call("POST", "/poll", 200)
	if call("GET", "/github-proxy/"+job, 200) != "direct" {
		t.Fatal("expected direct mode")
	}
	var n int
	must(t, a.db.read.QueryRow("SELECT count(*) FROM audit WHERE action='update.proxy' AND actor='admin'").Scan(&n))
	if n != 3 {
		t.Fatal("audit count", n)
	}
	must(t, a.verifyAudit(t.Context()))
}
