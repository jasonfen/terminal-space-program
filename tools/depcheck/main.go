//go:build ignore

// depcheck reports the dependency problems `go list -m -u` alone does not show
// as a problem: a deprecated module, a newer major version, a module that has
// moved to a new path, and a Go release our CI is behind on (#1199). Standard
// library only. The ignore tag keeps packagers that build ./... (nixpkgs) from
// installing it.
//
//	go run tools/depcheck/main.go              # markdown report for ./go.mod
//	go run tools/depcheck/main.go -expect a,b  # also fail unless a and b are flagged
//	go test tools/depcheck/main.go tools/depcheck/main_test.go
//
// Exit 0: checked (with or without findings). 1: self-test failed. 2: a lookup
// failed, so the report cannot be trusted. `go run` turns 2 into 1.
//
// It shells out to `go list -m -u -json all` (versions, deprecation notices),
// asks the module proxy two questions per module:
//  1. does <path>/v(N+1) exist? (a newer major, even one that now lives elsewhere)
//  2. what module path does the newest release declare? (a move without a new major)
//
// and compares the workflows' `go-version:` with go.dev's supported releases.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type module struct {
	Path, Version, Deprecated string
	Main, Indirect            bool
	Update                    *struct{ Version string }
	Error                     *struct{ Err string }
}

// target is what makes a finding the same as last month's: it leaves out patch
// versions, so a new release of a known major does not reopen the question.
type finding struct{ path, ours, kind, detail, target string }

var (
	proxyURL   = "https://proxy.golang.org/"
	goURL      = "https://go.dev/dl/?mode=json"
	client     = &http.Client{Timeout: 20 * time.Second}
	retryDelay = time.Second
)

// lookups bounds the module checks in flight.
const lookups = 16

var errNotFound = errors.New("not found")

// get returns the body of url. Only 404 and 410 mean "not there"; anything else
// that is not a 200 is retried and then an error.
func get(url string) (body []byte, err error) {
	for try := range 3 {
		time.Sleep(time.Duration(try) * retryDelay)
		var resp *http.Response
		if resp, err = client.Get(url); err != nil {
			continue
		}
		body, err = io.ReadAll(resp.Body)
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
			return nil, errNotFound
		case resp.StatusCode != http.StatusOK:
			err = fmt.Errorf("%s: %s", url, resp.Status)
		case err == nil:
			return body, nil
		}
	}
	return nil, err
}

var (
	upperRE  = regexp.MustCompile(`[A-Z]`)
	majorRE  = regexp.MustCompile(`^(.*)/v(\d+)$`)
	moduleRE = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)`)
)

// proxyGet returns a module-proxy file, or nil when it is not there.
func proxyGet(suffix string) ([]byte, error) {
	// The proxy spells an upper-case letter as "!" plus its lower-case form.
	esc := upperRE.ReplaceAllStringFunc(suffix, func(s string) string { return "!" + strings.ToLower(s) })
	body, err := get(proxyURL + esc)
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	return body, err
}

// latest returns the newest version on path and the module path that version declares.
func latest(path string) (version, declares string, err error) {
	body, err := proxyGet(path + "/@latest")
	if err != nil || body == nil {
		return "", "", err
	}
	var info struct{ Version string }
	if err := json.Unmarshal(body, &info); err != nil || info.Version == "" {
		return "", "", fmt.Errorf("%s/@latest: unreadable answer %q", path, body)
	}
	mod, err := proxyGet(path + "/@v/" + info.Version + ".mod")
	if m := moduleRE.FindSubmatch(mod); m != nil {
		declares = string(m[1])
	}
	return info.Version, declares, err
}

func check(m module) (out []finding, err error) {
	add := func(kind, detail, target string) {
		out = append(out, finding{m.Path, m.Version, kind, detail, target})
	}
	if m.Deprecated != "" {
		add("deprecated", m.Deprecated, m.Deprecated)
	}
	if strings.HasPrefix(m.Path, "gopkg.in/") {
		return out, nil
	}
	base, major := m.Path, 1
	if g := majorRE.FindStringSubmatch(m.Path); g != nil {
		base = g[1]
		major, _ = strconv.Atoi(g[2])
	}
	v, declares, err := latest(m.Path)
	if err != nil {
		return nil, err
	}
	if declares != "" && declares != m.Path {
		add("moved", fmt.Sprintf("newest release %s declares path %s", v, declares), declares)
	}
	if m.Indirect {
		return out, nil // we do not choose an indirect module's major; deprecated and moved are enough
	}
	for next := major + 1; ; next++ {
		p := base + "/v" + strconv.Itoa(next)
		v, declares, err := latest(p)
		if err != nil {
			return nil, err
		}
		if v == "" {
			return out, nil
		}
		if strings.Contains(v, "-") {
			continue // alpha, beta, rc or untagged: not a release yet
		}
		if declares == "" {
			declares = p
		}
		add("new major", fmt.Sprintf("%s at %s", v, declares), declares)
	}
}

// checkAll runs check on every module, a few at a time, keeping module order.
func checkAll(mods []module) ([]finding, error) {
	found := make([][]finding, len(mods))
	errs := make([]error, len(mods))
	slots := make(chan struct{}, lookups)
	var wg sync.WaitGroup
	for i, m := range mods {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			found[i], errs[i] = check(m)
			<-slots
		}()
	}
	wg.Wait()
	return slices.Concat(found...), errors.Join(errs...)
}

var (
	goKeyRE     = regexp.MustCompile(`(?m)^[ \t-]*go-version(-file)?:[ \t]*(.*)$`)
	goVersionRE = regexp.MustCompile(`^["']?\^?~?1\.(\d+)(\.[0-9x]+)?["']?[ \t]*(#.*)?$`)
)

// workflowGo returns the Go minor versions the workflows in dir ask for, each
// with the files that name it. A value it cannot read is an error, not a skip.
func workflowGo(dir string) (map[int][]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.y*ml"))
	if err != nil {
		return nil, err
	}
	uses := map[int][]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		for _, line := range goKeyRE.FindAllStringSubmatch(string(b), -1) {
			v := goVersionRE.FindStringSubmatch(strings.TrimSpace(line[2]))
			if line[1] != "" || v == nil {
				return nil, fmt.Errorf("%s: cannot read the Go version from %q", f, strings.TrimSpace(line[0]))
			}
			minor, _ := strconv.Atoi(v[1])
			if name := filepath.Base(f); !slices.Contains(uses[minor], name) {
				uses[minor] = append(uses[minor], name)
			}
		}
	}
	if len(uses) == 0 {
		return nil, fmt.Errorf("no go-version in %s", dir)
	}
	return uses, nil
}

var goReleaseRE = regexp.MustCompile(`^go1\.(\d+)(\.\d+)?$`)

// checkGo compares the workflows' Go with go.dev's list. Go supports the two
// newest majors (1.N).
func checkGo(dir string) (out []finding, err error) {
	uses, err := workflowGo(dir)
	if err != nil {
		return nil, err
	}
	body, err := get(goURL)
	if err != nil {
		return nil, fmt.Errorf("go.dev: %w", err)
	}
	var releases []struct {
		Version string
		Stable  bool
	}
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, fmt.Errorf("go.dev: %w", err)
	}
	newest := 0
	for _, r := range releases {
		if m := goReleaseRE.FindStringSubmatch(r.Version); m != nil && r.Stable {
			n, _ := strconv.Atoi(m[1])
			newest = max(newest, n)
		}
	}
	if newest == 0 {
		return nil, fmt.Errorf("go.dev: no stable release in %q", body)
	}

	var minors []int
	var each []string
	for n := range uses {
		minors = append(minors, n)
	}
	slices.Sort(minors)
	for _, n := range minors {
		each = append(each, fmt.Sprintf("1.%d in %s", n, strings.Join(uses[n], ", ")))
	}
	oldest, ours := minors[0], fmt.Sprintf("1.%d", minors[0])
	add := func(kind, detail, target string) {
		out = append(out, finding{"go", ours, kind, detail, target})
	}
	if len(minors) > 1 {
		d := strings.Join(each, "; ")
		add("workflows disagree", d, d)
	}
	if oldest < newest {
		add("new major", fmt.Sprintf("Go 1.%d is out", newest), strconv.Itoa(newest))
	}
	if oldest < newest-1 {
		add("unsupported", fmt.Sprintf("security fixes only for Go 1.%d and 1.%d", newest, newest-1), "")
	}
	return out, nil
}

// cell keeps text written by a module's author from breaking the table or
// mentioning people once it is in an issue.
func cell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return "`" + strings.NewReplacer("`", "'", "|", `\|`).Replace(s) + "`"
}

// report renders the markdown. The depcheck-key comment is present only when
// there are findings; tools/depcheck/issue.sh reads it.
func report(w io.Writer, modules int, findings []finding, behind []string) {
	fmt.Fprintf(w, "Checked %d modules. %d need a decision; %d direct modules have a routine update.\n\n", modules, len(findings), len(behind))
	if len(findings) > 0 {
		key := sha256.New()
		fmt.Fprintln(w, "| Module | Ours | Problem | Detail |\n|---|---|---|---|")
		for _, f := range findings {
			fmt.Fprintf(w, "| `%s` | %s | %s | %s |\n", f.path, f.ours, f.kind, cell(f.detail))
			fmt.Fprintf(key, "%q %q %q %q\n", f.path, f.ours, f.kind, f.target)
		}
		fmt.Fprintf(w, "\n<!-- depcheck-key: %x -->\n\n", key.Sum(nil))
	}
	for _, b := range behind {
		fmt.Fprintln(w, "- routine:", b)
	}
}

// missing returns the first wanted path with no finding. A full module path and
// "go" are matched exactly.
func missing(expect string, findings []finding) string {
	for _, want := range strings.Split(expect, ",") {
		if want != "" && !slices.ContainsFunc(findings, func(f finding) bool { return f.path == want }) {
			return want
		}
	}
	return ""
}

func fatal(what string, err error) {
	fmt.Fprintf(os.Stderr, "depcheck: %s: %v\n", what, err)
	os.Exit(2) // a failed lookup must not read as "nothing found"
}

func main() {
	expect := flag.String("expect", "", "comma-separated module paths (or go) that must be flagged (self-test)")
	all := flag.Bool("indirect", true, "check indirect modules too")
	modfile := flag.String("modfile", "", "read this go.mod copy instead of ./go.mod (self-test)")
	workflows := flag.String("workflows", ".github/workflows", "directory of workflows naming our Go version")
	flag.Parse()

	args := []string{"list", "-m", "-u", "-json"}
	if *modfile != "" {
		args = append(args, "-modfile="+*modfile)
	}
	cmd := exec.Command("go", append(args, "all")...)
	cmd.Stderr = os.Stderr
	raw, err := cmd.Output()
	if err != nil {
		fatal("go list", err)
	}
	var mods []module
	var behind []string
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	for dec.More() {
		var m module
		if err := dec.Decode(&m); err != nil {
			fatal("decode", err)
		}
		if m.Error != nil {
			fatal(m.Path, errors.New(m.Error.Err))
		}
		if m.Main || (m.Indirect && !*all) {
			continue
		}
		mods = append(mods, m)
		if m.Update != nil && !m.Indirect {
			behind = append(behind, fmt.Sprintf("`%s` %s -> %s", m.Path, m.Version, m.Update.Version))
		}
	}
	if len(mods) == 0 {
		fatal("go list", errors.New("no modules"))
	}
	findings, err := checkAll(mods)
	if err != nil {
		fatal("proxy", err)
	}
	goFindings, err := checkGo(*workflows)
	if err != nil {
		fatal("Go version", err)
	}
	findings = append(findings, goFindings...)

	report(os.Stdout, len(mods), findings, behind)
	if want := missing(*expect, findings); want != "" {
		fmt.Fprintf(os.Stderr, "depcheck: SELF-TEST FAILED: %s was not flagged\n", want)
		os.Exit(1)
	}
}
