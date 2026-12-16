package daemon

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monobuild/monobuild/api"
)

func request(dir string) BuildRequest {
	return BuildRequest{Workspace: Workspace{Type: WorkspaceLocalPath, Path: dir}}
}

func TestClientRun(t *testing.T) {
	d := startDaemon(t, nil)
	client := api.NewClient(d.socket)
	if info, err := client.Info(context.Background()); err != nil || info.Version != "test" {
		t.Fatalf("info %+v, %v", info, err)
	}
	var stdout, stderr bytes.Buffer
	dir := d.workspace(t, `{"label": "a", "commands": ["echo out", "echo err >&2"]}`)
	if err := client.Run(context.Background(), request(dir), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "out\n" || stderr.String() != "err\n" {
		t.Fatalf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}

func TestClientRunFails(t *testing.T) {
	d := startDaemon(t, nil)
	err := api.NewClient(d.socket).Run(context.Background(), request(d.workspace(t, `{"label": "a", "commands": ["exit 3"]}`)), &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("got %v", err)
	}
}

func TestClientProblem(t *testing.T) {
	d := startDaemon(t, nil)
	r := request(d.workspace(t, `{"label": "a"}`))
	r.Limit = "nope"
	_, err := api.NewClient(d.socket).Create(context.Background(), r)
	if problem, ok := errors.AsType[*Problem](err); !ok || problem.Code != "INVALID_BUILD" {
		t.Fatalf("got %v", err)
	}
}

func TestClientRunCancel(t *testing.T) {
	d := startDaemon(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()
	err := api.NewClient(d.socket).Run(ctx, request(d.workspace(t, `{"label": "a", "commands": ["sleep 30"]}`)), &bytes.Buffer{}, &bytes.Buffer{})
	if !errors.Is(err, api.ErrCancelled) || time.Since(begin) > 5*time.Second {
		t.Fatalf("got %v after %s", err, time.Since(begin))
	}
}

func TestClientWaitingMessage(t *testing.T) {
	d := startDaemon(t, nil)
	client := api.NewClient(d.socket)
	dir := d.workspace(t, `{"label": "a", "commands": ["sleep 0.3"]}`)
	first := d.create(t, dir)
	var stderr bytes.Buffer
	if err := client.Run(context.Background(), request(dir), &bytes.Buffer{}, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "waiting for build "+first.ID) {
		t.Fatalf("stderr %q", stderr.String())
	}
}

func TestClientNoDaemon(t *testing.T) {
	if _, err := api.NewClient(t.TempDir() + "/missing.sock").Info(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}
