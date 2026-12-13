package gui

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/harnesslink"
	"github.com/yetone/magpie/internal/testenv"
)

func TestHarnessDesktopRoutes(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"object":"list","data":[{"id":"group/fixture","magpie_label":"Fixtures"}]}`)
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("MAGPIE_ADDR", strings.TrimPrefix(gateway.URL, "http://"))
	var links []string
	open := func(link string, _ func(string) error) error {
		links = append(links, link)
		if strings.HasPrefix(link, "xfriend:") {
			return errors.New("no desktop handler")
		}
		return nil
	}
	mux := http.NewServeMux()
	harnessLinkRoutes(mux, &transferWindow{}, open)
	webMux := http.NewServeMux()
	harnessLinkRoutes(webMux, webHost{}, open)

	const selection = `{"targets":["xbots","xfriend"],"models":["group/fixture"]}`
	request := func(mux *http.ServeMux, method, route, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/harness-link/"+route, strings.NewReader(body)))
		return w
	}
	if got := request(webMux, http.MethodPost, "connect", selection).Code; got != http.StatusNotFound || len(links) != 0 {
		t.Fatal("web requested a local pairing")
	}
	if got := request(mux, http.MethodPost, "connect", selection+` {}`).Code; got != http.StatusBadRequest || len(links) != 0 {
		t.Fatal("invalid payload requested a pairing")
	}
	w := request(mux, http.MethodPost, "connect", selection)
	var result []harnesslink.Launch
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result) != 2 ||
		result[0].Error != "" || result[1].Error != "HARNESS_APP_UNAVAILABLE" ||
		!slices.Equal(links, []string{"xbots://models/connect-magpie", "xfriend://models/connect-magpie"}) {
		t.Fatalf("desktop launch: %d %s %v", w.Code, w.Body.String(), links)
	}
	w = request(mux, http.MethodGet, "status", "")
	var status harnesslink.Status
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &status) != nil || len(status.Requests) != 2 ||
		status.Requests[0].State != "waiting" || status.Requests[1].State != "failed" {
		t.Fatalf("one app's failed launch affected the other: %d %s", w.Code, w.Body.String())
	}
}
