package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func TestCreateClientVersion(t *testing.T) {
	defer func(v string) { testVersion = v }(testVersion)
	testVersion = "1.4.0"
	d := startDaemon(t, nil)
	dir := d.workspace(t, `{"label": "a"}`)
	for clientVersion, want := range map[string]int{
		"":        http.StatusBadRequest, // no header: an old client or a hand-made request
		"2.0.0":   http.StatusBadRequest,
		"v1.9.1":  http.StatusCreated,
		"develop": http.StatusCreated,
	} {
		body, _ := json.Marshal(request(dir))
		req, _ := http.NewRequest(http.MethodPost, "http://daemon/v1/builds", bytes.NewReader(body))
		if clientVersion != "" {
			req.Header.Set(ClientVersionHeader, clientVersion)
		}
		resp, err := d.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Errorf("client %q: got %d, want %d", clientVersion, resp.StatusCode, want)
		}
		if want == http.StatusBadRequest {
			if _, code := problemCode(t, resp); code != "CLIENT_VERSION_INCOMPATIBLE" {
				t.Errorf("client %q: code %s", clientVersion, code)
			}
		}
		_ = resp.Body.Close()
	}
}
