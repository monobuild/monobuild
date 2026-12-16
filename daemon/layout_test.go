package daemon

import (
	"strings"
	"testing"
	"time"
)

func TestLayoutGraph(t *testing.T) {
	info := Build{ID: "B", Stages: []Stage{
		{Label: "Stage 0", Configurations: []Configuration{{Label: "lib", Status: ConfigurationSucceeded}, {Label: "docs"}}},
		{Label: "Stage 1", Configurations: []Configuration{{Label: "api", Dependencies: []string{"lib", "missing"}}}},
	}}
	g := layoutGraph(info, "api")
	if len(g.Columns) != 2 || len(g.Nodes) != 3 {
		t.Fatalf("columns %d, nodes %d", len(g.Columns), len(g.Nodes))
	}
	if len(g.Edges) != 1 {
		t.Fatalf("edges %v: a dependency outside the build must not get an edge", g.Edges)
	}
	lib, api := g.Nodes[0], g.Nodes[2]
	if api.X <= lib.X || !api.Selected || lib.Selected {
		t.Fatalf("lib %+v, api %+v", lib, api)
	}
	if !strings.HasPrefix(g.Edges[0], "M") || api.Href != "/builds/B?configuration=api#output" {
		t.Fatalf("edge %q, href %q", g.Edges[0], api.Href)
	}
	for _, n := range g.Nodes {
		if n.X+nodeWidth > g.Width || n.Y+nodeHeight > g.Height {
			t.Fatalf("node %s outside %dx%d", n.Full, g.Width, g.Height)
		}
	}
}

func TestLayoutGraphEmpty(t *testing.T) {
	if g := layoutGraph(Build{}, ""); g.Width <= 0 || g.Height <= 0 {
		t.Fatalf("size %dx%d", g.Width, g.Height)
	}
}

func TestFormatDuration(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{0: "0s", 59 * time.Second: "59s", 61 * time.Second: "1m 01s", 125*time.Minute + 3*time.Second: "125m 03s"} {
		end := start.Add(d)
		if got := formatDuration(&start, &end); got != want {
			t.Errorf("%v: got %q, want %q", d, got, want)
		}
	}
	if formatDuration(nil, nil) != "" {
		t.Error("no start must give an empty string")
	}
}
