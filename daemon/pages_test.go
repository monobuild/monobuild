package daemon

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/monobuild/monobuild/api"
)

func webBody(t *testing.T, url string) (int, string) {
	t.Helper()
	resp := webGet(t, url, "")
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestOverviewPage(t *testing.T) {
	d, web := startWeb(t)
	done := d.create(t, d.workspace(t, `{"label": "a"}`))
	d.events(t, done.ID)
	running := d.create(t, d.workspace(t, `{"label": "a", "commands": ["sleep 30"]}`))
	t.Cleanup(func() { _ = api.NewClient(d.socket).Cancel(t.Context(), running.ID) })

	status, body := webBody(t, web+"/")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	running1, history := strings.Index(body, `id="running"`), strings.Index(body, `id="history"`)
	if running1 < 0 || history < 0 || !strings.Contains(body[running1:history], running.ID) || !strings.Contains(body[history:], done.ID) {
		t.Fatalf("running or history misses a build:\n%s", body)
	}
	if !strings.Contains(body, "Last 7 days") {
		t.Fatal("history length missing")
	}
	if status, body := webBody(t, web+"/fragments/history?limit=1"); status != http.StatusOK || strings.Contains(body, "<html") {
		t.Fatalf("fragment %d %s", status, body)
	}
}

func TestBuildPage(t *testing.T) {
	d, web := startWeb(t)
	dir := d.repo(t, map[string]string{
		"a": `{"label": "a", "commands": ["echo 'hello <b>'", "echo warn >&2"]}`,
		"b": `{"label": "b", "dependencies": ["a"]}`,
	})
	build := d.create(t, dir)
	d.events(t, build.ID)

	status, body := webBody(t, web+"/builds/"+build.ID)
	if status != http.StatusOK || !strings.Contains(body, `<path class="edge"`) || !strings.Contains(body, "Select a configuration") {
		t.Fatalf("status %d:\n%s", status, body)
	}
	if strings.Contains(body, "hx-trigger=\"every 2s\"") {
		t.Fatal("a finished build must not poll")
	}

	_, body = webBody(t, web+"/builds/"+build.ID+"?configuration=a")
	if !strings.Contains(body, `<span class="stdout">hello &lt;b&gt;`) || !strings.Contains(body, `<span class="stderr">warn`) {
		t.Fatalf("output missing or not escaped:\n%s", body)
	}
	if !strings.Contains(body, `class="node status-succeeded selected"`) {
		t.Fatal("selected node not marked")
	}
}

func TestOutputFragmentAppends(t *testing.T) {
	d, web := startWeb(t)
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["echo one", "sleep 30"]}`))
	t.Cleanup(func() { _ = api.NewClient(d.socket).Cancel(t.Context(), build.ID) })
	var body string
	for range 100 { // wait for the first line
		if _, body = webBody(t, web+"/builds/"+build.ID+"/output?configuration=a"); strings.Contains(body, "one") {
			break
		}
	}
	if !strings.Contains(body, `id="output-poller"`) {
		t.Fatalf("running configuration must poll:\n%s", body)
	}
	after := body[strings.Index(body, "after=")+len("after="):]
	after = after[:strings.IndexAny(after, `"&`)]
	_, more := webBody(t, web+"/builds/"+build.ID+"/output?configuration=a&after="+url.QueryEscape(after))
	if strings.Contains(more, "one") || !strings.Contains(more, `id="output-poller"`) {
		t.Fatalf("append fragment repeats old output or stops polling:\n%s", more)
	}
}

func TestBuildPageUnknown(t *testing.T) {
	_, web := startWeb(t)
	if status, _ := webBody(t, web+"/builds/AAAAAAAAAAAAAAAAAAAAAAAAAA"); status != http.StatusNotFound {
		t.Fatalf("got %d", status)
	}
	if status, _ := webBody(t, web+"/builds/../../etc/passwd"); status == http.StatusOK {
		t.Fatal("path traversal returned a page")
	}
}

func TestShorten(t *testing.T) {
	if got := shorten("web-frontend-with-a-long-name"); got != "web-frontend-with-a-l…" || len([]rune(got)) != labelLength {
		t.Fatalf("got %q", got)
	}
	if shorten("api") != "api" {
		t.Fatal("short label changed")
	}
}

func TestStaticFilesRevalidate(t *testing.T) {
	_, web := startWeb(t)
	resp := webGet(t, web+"/static/style.css", "")
	etag := resp.Header.Get("ETag")
	if etag == "" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("headers %v", resp.Header)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, web+"/static/style.css", nil)
	req.Header.Set("If-None-Match", etag)
	again, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = again.Body.Close()
	if again.StatusCode != http.StatusNotModified {
		t.Fatalf("got %d, want 304", again.StatusCode)
	}
}

func TestHistoryPages(t *testing.T) {
	var buf strings.Builder
	view := overviewView{History: []Build{{ID: "X"}}, Page: 2, Pages: 3}
	if err := pages.ExecuteTemplate(&buf, "history", view); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`hx-get="/fragments/history?page=2"`, `href="/?page=1"`, "Newer", "Page 2 of 3", `href="/?page=3"`, "Older"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("page 2 of 3 misses %q:\n%s", want, buf.String())
		}
	}
	buf.Reset()
	if err := pages.ExecuteTemplate(&buf, "history", overviewView{History: []Build{{ID: "X"}}, Page: 1, Pages: 1}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "pager") {
		t.Errorf("one page has a pager:\n%s", buf.String())
	}

	d, web := startWeb(t)
	plain := d.create(t, d.workspace(t, `{"label": "a"}`))
	d.events(t, plain.ID)
	withArtifact := d.create(t, d.workspace(t, `{"label": "a", "artifacts": ["out.txt"], "commands": ["echo x > out.txt"]}`))
	d.events(t, withArtifact.ID)
	_, body := webBody(t, web+"/fragments/history?page=9") // after the last page: the last page
	if !strings.Contains(body, plain.ID) || !strings.Contains(body, withArtifact.ID) {
		t.Fatalf("page after the last page:\n%s", body)
	}
	if !strings.Contains(body, `href="/builds/`+withArtifact.ID+`#artifacts" class="mono nowrap">1 file · 2 bytes</a>`) || !strings.Contains(body, `<span class="meta">none</span>`) {
		t.Fatalf("artifacts column:\n%s", body)
	}
}

func TestOutputEmpty(t *testing.T) {
	d, web := startWeb(t)
	build := d.create(t, d.workspace(t, `{"label": "a", "commands": ["true"]}`))
	d.events(t, build.ID) // wait for the end
	if _, body := webBody(t, web+"/builds/"+build.ID+"?configuration=a"); !strings.Contains(body, `<p id="output-empty" class="hint">No output.</p>`) {
		t.Fatalf("no hint for a configuration without output:\n%s", body)
	}
	build = d.create(t, d.workspace(t, `{"label": "a", "commands": ["echo one"]}`))
	d.events(t, build.ID)
	if _, body := webBody(t, web+"/builds/"+build.ID+"?configuration=a"); !strings.Contains(body, `id="output-empty" class="hint" hidden`) {
		t.Fatalf("hint shown for a configuration with output:\n%s", body)
	}
}

func TestHistoryFilter(t *testing.T) {
	d, web := startWeb(t)
	okDir := d.workspace(t, `{"label": "a"}`)
	failDir := d.workspace(t, `{"label": "a", "commands": ["exit 1"]}`)
	ok := d.create(t, okDir)
	d.events(t, ok.ID)
	failed := d.create(t, failDir)
	d.events(t, failed.ID)
	okDir, failDir = ok.Workspace.Path, failed.Workspace.Path // the daemon resolves links in the path

	_, body := webBody(t, web+"/")
	if !strings.Contains(body, `<option value="`+okDir+`">`) || !strings.Contains(body, `<option value="failed">`) {
		t.Fatalf("filter options missing:\n%s", body)
	}
	for query, want := range map[string]string{
		"status=failed":                         failed.ID,
		"status=succeeded":                      ok.ID,
		"workspace=" + url.QueryEscape(failDir): failed.ID,
	} {
		_, body := webBody(t, web+"/fragments/history?"+query)
		other := ok.ID
		if want == ok.ID {
			other = failed.ID
		}
		if !strings.Contains(body, want) || strings.Contains(body, other) {
			t.Errorf("%s: want only %s:\n%s", query, want, body)
		}
	}
	_, body = webBody(t, web+"/fragments/history?status=succeeded&workspace="+url.QueryEscape(failDir))
	if !strings.Contains(body, "No finished build matches the filter.") {
		t.Errorf("empty filter result:\n%s", body)
	}
	_, body = webBody(t, web+"/?status=failed")
	if !strings.Contains(body, `<option value="failed" selected>`) || !strings.Contains(body, `hx-get="/fragments/history?page=1&amp;status=failed"`) {
		t.Errorf("the page does not keep the filter:\n%s", body)
	}
}
