//go:build ignore

package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// serve points both lookups at a local server. A path missing from pages is a
// 404; a page that is a number is that status.
func serve(t *testing.T, pages map[string]string) (hits map[string]int) {
	t.Helper()
	hits = map[string]int{}
	lock := make(chan struct{}, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock <- struct{}{}
		hits[r.URL.Path]++
		<-lock
		body, ok := pages[r.URL.Path]
		var status int
		switch {
		case !ok:
			w.WriteHeader(404)
		case len(body) == 3 && body[0] >= '4':
			fmt.Sscan(body, &status)
			w.WriteHeader(status)
		default:
			io.WriteString(w, body)
		}
	}))
	oldProxy, oldGo, oldDelay := proxyURL, goURL, retryDelay
	proxyURL, goURL, retryDelay = s.URL+"/", s.URL+"/dl", 0
	t.Cleanup(func() { s.Close(); proxyURL, goURL, retryDelay = oldProxy, oldGo, oldDelay })
	return hits
}

func release(pages map[string]string, path, version, declares string) {
	pages["/"+path+"/@latest"] = `{"Version":"` + version + `"}`
	pages["/"+path+"/@v/"+version+".mod"] = "module " + declares + "\n"
}

func kinds(found []finding) (out []string) {
	for _, f := range found {
		out = append(out, f.path+" "+f.kind+" "+f.target)
	}
	return out
}

func TestCheck(t *testing.T) {
	pages := map[string]string{}
	release(pages, "x.io/Old", "v1.2.0", "x.io/Old")
	release(pages, "x.io/Old/v2", "v2.0.1", "new.io/old/v2")
	release(pages, "x.io/moved", "v0.4.0", "new.io/moved")
	release(pages, "x.io/beta", "v1.0.0", "x.io/beta")
	release(pages, "x.io/beta/v2", "v2.0.0-rc.1", "x.io/beta/v2")
	// The proxy spells upper case as "!x".
	for k, v := range pages {
		delete(pages, k)
		pages[strings.ReplaceAll(k, "O", "!o")] = v
	}
	serve(t, pages)

	found, err := checkAll([]module{
		{Path: "x.io/Old", Deprecated: "use new.io/old/v2"},
		{Path: "x.io/moved"},
		{Path: "x.io/beta"},
		{Path: "x.io/Old", Indirect: true}, // no major for an indirect module
		{Path: "x.io/gone"},
	})
	want := []string{
		"x.io/Old deprecated use new.io/old/v2",
		"x.io/Old new major new.io/old/v2",
		"x.io/moved moved new.io/moved",
	}
	if err != nil || !slices.Equal(kinds(found), want) {
		t.Fatalf("err %v\ngot  %q\nwant %q", err, kinds(found), want)
	}
}

func TestLookupStatus(t *testing.T) {
	hits := serve(t, map[string]string{"/gone/@latest": "410", "/busy/@latest": "503", "/slow/@latest": "429",
		"/x.io/a/@latest": `{"Version":"v1.0.0"}`, "/x.io/a/v2/@latest": "503"})
	for _, p := range []string{"missing", "gone"} {
		if v, _, err := latest(p); v != "" || err != nil {
			t.Errorf("%s: want not there, got %q %v", p, v, err)
		}
	}
	for _, p := range []string{"busy", "slow"} {
		if _, _, err := latest(p); err == nil {
			t.Errorf("%s: want an error", p)
		}
		if n := hits["/"+p+"/@latest"]; n != 3 {
			t.Errorf("%s: %d tries, want 3", p, n)
		}
	}
	if _, err := checkAll([]module{{Path: "x.io/a"}}); err == nil {
		t.Error("a failed major lookup read as nothing found")
	}
}

func workflows(t *testing.T, values ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i, v := range values {
		body := "steps:\n  - uses: actions/setup-go@v6\n    with:\n      " + v + "\n"
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("w%d.yml", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const goList = `[{"version":"go1.27.5","stable":true},{"version":"go1.26.12","stable":true},{"version":"go1.28.0","stable":false}]`

func TestCheckGo(t *testing.T) {
	serve(t, map[string]string{"/dl": goList})
	for _, c := range []struct {
		values []string
		want   []string
	}{
		{[]string{"go-version: '1.27'"}, nil},
		{[]string{"go-version: '1.26'"}, []string{"go new major 27"}}, // oldest supported
		{[]string{"go-version: '1.25'"}, []string{"go new major 27", "go unsupported "}},
		{[]string{"go-version: '1.27'", "go-version: '1.26'"},
			[]string{"go workflows disagree 1.26 in w1.yml; 1.27 in w0.yml", "go new major 27"}},
	} {
		found, err := checkGo(workflows(t, c.values...))
		if err != nil || !slices.Equal(kinds(found), c.want) {
			t.Errorf("%q: err %v, got %q want %q", c.values, err, kinds(found), c.want)
		}
	}
}

func TestGoListUnreadable(t *testing.T) {
	for _, page := range []string{"503", "404", "[]", "<html>"} {
		serve(t, map[string]string{"/dl": page})
		if _, err := checkGo(workflows(t, "go-version: '1.27'")); err == nil {
			t.Errorf("%s: want an error", page)
		}
	}
}

func TestWorkflowGo(t *testing.T) {
	for _, v := range []string{"go-version: '1.26'", `go-version: "1.26.x"`, "go-version: 1.26.3 # pinned", "go-version: ^1.26"} {
		got, err := workflowGo(workflows(t, v))
		if err != nil || len(got) != 1 || got[26] == nil {
			t.Errorf("%q: got %v %v", v, got, err)
		}
	}
	for _, v := range []string{"go-version: ${{ matrix.go }}", "go-version: stable", "go-version-file: go.mod", "cache: true"} {
		if got, err := workflowGo(workflows(t, "go-version: '1.26'", v)); err == nil && v != "cache: true" {
			t.Errorf("%q: want an error, got %v", v, got)
		}
	}
	if _, err := workflowGo(workflows(t, "cache: true")); err == nil {
		t.Error("no go-version anywhere: want an error")
	}
}

func rendered(found ...finding) string {
	var b bytes.Buffer
	report(&b, 3, found, nil)
	return b.String()
}

func keyOf(s string) string {
	_, k, _ := strings.Cut(s, "depcheck-key: ")
	k, _, _ = strings.Cut(k, " ")
	return k
}

func TestReportKey(t *testing.T) {
	f := finding{"x.io/a", "v1.0.0", "new major", "v2.0.0 at x.io/a/v2", "x.io/a/v2"}
	patched, other := f, f
	patched.detail = "v2.0.1 at x.io/a/v2"
	other.target = "x.io/a/v3"
	if keyOf(rendered(f)) == "" || keyOf(rendered(f)) != keyOf(rendered(patched)) {
		t.Error("a patch release of a known major must not change the key")
	}
	if keyOf(rendered(f)) == keyOf(rendered(other)) {
		t.Error("another major must change the key")
	}
	if strings.Contains(rendered(), "depcheck-key") {
		t.Error("no findings, no key")
	}
	f.detail = "ask @someone | `now`\n<!-- depcheck-key: 0 -->"
	if !strings.Contains(rendered(f), "| `ask @someone \\| 'now' <!-- depcheck-key: 0 -->` |") {
		t.Errorf("author's text escaped its cell:\n%s", rendered(f))
	}
}

func TestMissing(t *testing.T) {
	found := []finding{{path: "x.io/a"}, {path: "go"}}
	if got := missing("x.io/a,go", found); got != "" {
		t.Errorf("got %q", got)
	}
	if got := missing("x.io/a,x.io/b", found); got != "x.io/b" {
		t.Errorf("got %q", got)
	}
}

// TestIssueScript runs issue.sh with a stand-in gh that logs what it is asked.
func TestIssueScript(t *testing.T) {
	dir := t.TempDir()
	stub := `#!/bin/sh
[ "$1" = api ] && { cat "$STUB/list.json"; exit "${LIST_EXIT:-0}"; }
echo "$2 $3" >> "$STUB/log"
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUB", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	full := rendered(finding{path: "x.io/a", kind: "moved", target: "x.io/b"})
	clean := rendered()
	issue := func(state, body string) string {
		bot := `"user":{"login":"github-actions[bot]"}`
		return fmt.Sprintf(`[{"number":7,"title":"Dependencies need a decision","state":%q,"body":%q,%s},`+
			`{"number":8,"title":"Dependencies need a decision","state":"open","body":"","user":{"login":"stranger"}},`+
			`{"number":9,"title":"something else","state":"open","body":"",%s}]`,
			state, strings.ReplaceAll(body, "\n", "\r\n"), bot, bot)
	}
	old := "<!-- depcheck-key: 0000 -->"
	for _, c := range []struct {
		name, list, report string
		want               string
		fails              bool
	}{
		{"create", "[]", full, "create --title", false},
		{"nothing to report", "[]", clean, "", false},
		{"same", issue("open", full), full, "", false},
		{"same, closed by hand", issue("closed", full), full, "", false},
		{"changed", issue("open", old), full, "edit 7", false},
		{"changed, closed", issue("closed", old), full, "reopen 7;edit 7", false},
		{"all clear", issue("open", old), clean, "edit 7;close 7", false},
		{"already closed", issue("closed", old), clean, "", false},
		{"empty report", issue("open", old), "", "", true},
		{"list fails", "", full, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			os.Remove(filepath.Join(dir, "log"))
			os.WriteFile(filepath.Join(dir, "list.json"), []byte(c.list), 0o644)
			rep := filepath.Join(dir, "report.md")
			os.WriteFile(rep, []byte(c.report), 0o644)
			if c.name == "list fails" {
				t.Setenv("LIST_EXIT", "1")
			}
			// `go test file.go file_test.go` runs in the files' directory.
			out, err := exec.Command("bash", "issue.sh", rep).CombinedOutput()
			if (err != nil) != c.fails {
				t.Fatalf("err %v: %s", err, out)
			}
			log, _ := os.ReadFile(filepath.Join(dir, "log"))
			var got []string
			for _, l := range strings.Split(strings.TrimSpace(string(log)), "\n") {
				got = append(got, strings.Join(strings.Fields(l), " "))
			}
			if strings.Join(got, ";") != c.want {
				t.Errorf("gh calls %q, want %q", got, c.want)
			}
		})
	}
}
