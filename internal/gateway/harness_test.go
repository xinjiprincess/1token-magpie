package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

func TestHarnessGatewayScopeAndRoutes(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "0.0.0.0:3425")
	t.Setenv("MAGPIE_TRUST_PROXY", "1")
	if err := provider.SetBareModelIDs(true); err != nil {
		t.Fatal(err)
	}
	var refuseFirst atomic.Bool
	serveOn(t, "plan", "plan-secret", []string{"m1"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if refuseFirst.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"slow down"}}`)
			return
		}
		io.WriteString(w, `{"id":"from-plan","choices":[{"index":0,"message":{"role":"assistant","content":"first"},"finish_reason":"stop"}]}`)
	}))
	var spareCalls atomic.Int32
	serveOn(t, "spare", "spare-secret", []string{"m2"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			spareCalls.Add(1)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"id":"from-spare","object":"chat.completion.chunk","model":"m2","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"id":"call_1","index":0,"type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":null}]}`,
			`data: {"id":"from-spare","object":"chat.completion.chunk","model":"m2","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`data: [DONE]`,
		))
	}))
	for _, g := range []provider.Group{
		{Name: "Both", Members: []string{"plan/m1", "spare/m2"}, Routing: provider.Ordered},
		{Name: "Solo", Members: []string{"plan/m1"}, Routing: provider.Ordered},
	} {
		if err := provider.SaveGroup(g); err != nil {
			t.Fatal(err)
		}
	}
	key, err := access.HarnessKey("Xbot", []string{"plan/m1", "group/both"})
	if err != nil {
		t.Fatal(err)
	}
	h := New().Front()
	chat := func(model string) (int, string) {
		res := keysCall(h, http.MethodPost, "/v1/chat/completions", fromHere, key.Key, fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]}`, model))
		return res.Code, res.Body.String()
	}
	w := keysCall(h, http.MethodGet, "/v1/models", fromHere, key.Key, "", "Sec-Fetch-Mode", "cors", "User-Agent", "node", provider.DecidersHeader, "1", provider.DrawersHeader, "1")
	var catalog struct{ Data []struct{ ID string } }
	if w.Code != http.StatusOK || w.Header().Get(HarnessVersionHeader) != "1" || json.Unmarshal(w.Body.Bytes(), &catalog) != nil {
		t.Fatalf("preflight failed: %d %s", w.Code, w.Body.String())
	}
	var models []string
	for _, entry := range catalog.Data {
		models = append(models, entry.ID)
	}
	slices.Sort(models)
	if !slices.Equal(models, []string{"group/both", "plan/m1"}) {
		t.Fatalf("catalog scope widened to %v", models)
	}
	if code, body := chat("plan/m1"); code != http.StatusForbidden {
		t.Fatalf("provisional key ran a turn: %d %s", code, body)
	}
	if err := access.CommitHarnessKey(key.ID, ""); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/v1/messages", "/chat/completions", "/v1/magpie/keys", GoroutinesPath, "/v1/models?format=text"} {
		w := keysCall(h, http.MethodGet, route, fromHere, key.Key, "")
		if w.Code != http.StatusForbidden {
			t.Errorf("%s answered %d to a desktop credential", route, w.Code)
		}
	}
	for _, remote := range []struct {
		addr string
		hdr  []string
	}{
		{fromThere, nil},
		{fromHere, []string{"X-Forwarded-For", "192.168.0.8"}},
		{fromHere, []string{PagePortHeader, "1"}},
		{fromHere, []string{"Origin", "http://localhost:3000"}},
	} {
		w := keysCall(h, http.MethodGet, "/v1/models", remote.addr, key.Key, "", remote.hdr...)
		if w.Code != http.StatusForbidden {
			t.Errorf("forwarded request answered %d", w.Code)
		}
	}
	for _, model := range []string{"spare/m2", "group/solo", "m1", "both", "PLAN/m1"} {
		if code, body := chat(model); code != http.StatusForbidden {
			t.Errorf("%s answered %d %s", model, code, body)
		}
	}
	if code, body := chat("plan/m1"); code != http.StatusOK || !strings.Contains(body, "from-plan") {
		t.Fatalf("selected direct model failed: %d %s", code, body)
	}
	refuseFirst.Store(true)
	w = keysCall(h, http.MethodPost, "/v1/chat/completions", fromHere, key.Key, `{"model":"group/both","stream":true,"messages":[{"role":"user","content":"lookup"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`)
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, "from-spare") || !strings.Contains(body, `"name":"lookup"`) || spareCalls.Load() != 1 {
		t.Fatalf("selected route did not stream its fallback's tool call: %d %s (%d calls)", w.Code, body, spareCalls.Load())
	}
	if _, err := access.Update("off-key", access.Change{Key: key.ID}); err != nil {
		t.Fatal(err)
	}
	if w := keysCall(h, http.MethodGet, "/v1/models", fromHere, key.Key, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled key fell through to unkeyed loopback: %d", w.Code)
	}
	if err := access.RevokeHarnessKey(key.ID); err != nil {
		t.Fatal(err)
	}
	if w := keysCall(h, http.MethodGet, "/v1/models", fromHere, key.Key, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key fell through to unkeyed loopback: %d", w.Code)
	}
}
