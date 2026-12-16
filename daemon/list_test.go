package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"testing"
)

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func decodeLine(t *testing.T, line string) Event {
	t.Helper()
	var e Event
	if err := json.Unmarshal([]byte(line), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestListBuilds(t *testing.T) {
	d := startDaemon(t, nil)
	var ids []string
	for _, marker := range []string{`{"label": "a"}`, `{"label": "a", "commands": ["exit 1"]}`, `{"label": "a"}`} {
		build := d.create(t, d.workspace(t, marker))
		d.events(t, build.ID)
		ids = append(ids, build.ID)
	}

	first := decode[BuildList](t, d.do(t, http.MethodGet, "/v1/builds?limit=2", nil))
	if len(first.Items) != 2 || first.Items[0].ID != ids[2] || first.Items[1].ID != ids[1] || first.NextBefore == "" {
		t.Fatalf("first page %+v", first)
	}
	second := decode[BuildList](t, d.do(t, http.MethodGet, "/v1/builds?limit=2&before="+url.QueryEscape(first.NextBefore), nil))
	if len(second.Items) != 1 || second.Items[0].ID != ids[0] || second.NextBefore != "" {
		t.Fatalf("second page %+v", second)
	}
	failed := decode[BuildList](t, d.do(t, http.MethodGet, "/v1/builds?status=failed,cancelled", nil))
	if len(failed.Items) != 1 || failed.Items[0].ID != ids[1] {
		t.Fatalf("failed %+v", failed)
	}
	since := decode[BuildList](t, d.do(t, http.MethodGet, "/v1/builds?since="+url.QueryEscape(first.NextBefore), nil))
	if len(since.Items) != 2 {
		t.Fatalf("since %+v", since)
	}
}

func TestListBuildsInvalidQuery(t *testing.T) {
	d := startDaemon(t, nil)
	resp := d.do(t, http.MethodGet, "/v1/builds?limit=0&status=done&since=yesterday", nil)
	problem := decode[Problem](t, resp)
	if resp.StatusCode != http.StatusUnprocessableEntity || len(problem.Validation) != 3 {
		t.Fatalf("got %d %+v", resp.StatusCode, problem)
	}
}
