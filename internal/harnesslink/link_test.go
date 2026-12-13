package harnesslink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestHarnessLinkLifecycle(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	ctx := context.Background()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"fixture","choices":[{"index":0,"message":{"role":"assistant","content":"linked"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "fixture", Name: "Fixture", Key: "private-upstream-key", Chat: up.URL + "/v1", Models: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{Name: "Fixture group", Members: []string{"fixture/a"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(gateway.New().Front())
	t.Cleanup(server.Close)
	t.Setenv("MAGPIE_ADDR", strings.TrimPrefix(server.URL, "http://"))
	xbot := params{Target: "xbots", Profile: "desktop-workspace"}
	xfriend := params{Target: "xfriend", Profile: "account-9"}
	if _, err := claim(ctx, xbot); !errors.Is(err, ErrPending) {
		t.Fatalf("unsolicited local claim: %v", err)
	}
	if _, err := Prepare(ctx, []string{xbot.Target, xfriend.Target}, []string{"group/fixture-group"}); err != nil {
		t.Fatal(err)
	}
	claimTo := func(p params) (claimResult, params) {
		t.Helper()
		c, err := claim(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		p.Operation = c.OperationID
		return c, p
	}
	chat := func(key, model string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"fixture"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res.StatusCode
	}
	left, leftOp := claimTo(xbot)
	if _, err := claim(ctx, params{Target: xbot.Target, Profile: "other-profile"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second account claimed request: %v", err)
	}
	right, rightOp := claimTo(xfriend)
	if left.CallerKey == right.CallerKey || len(left.Models) != 1 || !bytes.Contains(left.Models[0], []byte(`"id":"group/fixture-group"`)) || bytes.Contains(left.Models[0], []byte("private-upstream-key")) {
		t.Fatal("the claim did not isolate the target credential and catalog")
	}
	if code := chat(left.CallerKey, "group/fixture-group"); code != http.StatusForbidden {
		t.Fatalf("provisional key sent a turn: %d", code)
	}
	for _, op := range []params{leftOp, rightOp, leftOp} {
		if err := commit(op); err != nil {
			t.Fatal(err)
		}
	}
	if code := chat(left.CallerKey, "group/fixture-group"); code != http.StatusOK {
		t.Fatalf("selected group: %d", code)
	}
	if _, err := Prepare(ctx, []string{xbot.Target}, []string{"group/fixture-group"}); err != nil {
		t.Fatal(err)
	}
	reused, retry := claimTo(xbot)
	if reused.CallerKey != left.CallerKey || reused.OperationID == left.OperationID || reused.SourceID != left.SourceID {
		t.Fatal("ordinary reconnect did not reuse the bound credential")
	}
	if err := commit(retry); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(ctx, []string{xbot.Target}, []string{"fixture/b"}); err != nil {
		t.Fatal(err)
	}
	changed, replace := claimTo(xbot)
	if err := abort(replace); err != nil {
		t.Fatal(err)
	}
	if _, err := readCatalog(ctx, changed.BaseURL, changed.CallerKey); err == nil {
		t.Fatal("aborted key was accepted")
	}
	if code := chat(left.CallerKey, "group/fixture-group"); code != http.StatusOK {
		t.Fatalf("aborting replacement impaired existing connection: %d", code)
	}
	status, err := CurrentStatus()
	if err != nil || len(status.Connections) != 2 || !status.Connections[0].Active {
		t.Fatalf("wrong status after failed replacement: %+v, %v", status, err)
	}
	if err := Disconnect(status.Connections[0].ID); err != nil {
		t.Fatal(err)
	}
	if chat(left.CallerKey, "group/fixture-group") != http.StatusUnauthorized || chat(right.CallerKey, "group/fixture-group") != http.StatusOK {
		t.Fatal("disconnect affected the wrong destination")
	}
	if _, err := Prepare(ctx, []string{xfriend.Target}, []string{"fixture/b"}); err != nil {
		t.Fatal(err)
	}
	if err := Disconnect(status.Connections[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := claim(ctx, xfriend); !errors.Is(err, ErrPending) {
		t.Fatalf("a pending relaunch could undo disconnect: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(settings.Dir(), "harness-link", "state.json"))
	if err != nil || bytes.Contains(b, []byte(left.CallerKey)) || bytes.Contains(b, []byte(right.CallerKey)) {
		t.Fatal("the operation store contains a credential or could not be read")
	}
	keys, err := access.List()
	if err != nil || len(keys) != 0 {
		t.Fatalf("aborted or superseded keys remained: %d (%v)", len(keys), err)
	}
}

func TestHarnessLinkRPCRequiresFreshDesktopOperation(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	input := strings.NewReader(`{"id":1,"method":"describe","params":{}}` + "\n" +
		`{"id":2,"method":"claim","params":{"target":"xfriend","profile_id":"owner"}}` + "\n" +
		`{"id":3,"method":"claim","params":{"target":"xfriend","profile_id":"owner","base_url":"http://elsewhere"}}` + "\n")
	var output bytes.Buffer
	if err := Serve(input, &output); err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(&output)
	var r response
	if err := d.Decode(&r); err != nil || r.Error != nil || r.Result.(map[string]any)["version"] != float64(Version) {
		t.Fatalf("describe: %v", err)
	}
	for _, want := range []problem{ErrPending, ErrInput} {
		r = response{}
		if err := d.Decode(&r); err != nil || r.Error == nil || r.Error.Code != want.Error() || r.Result != nil {
			t.Fatalf("expected %s: %v", want, err)
		}
	}
	if err := withSession(func(s *session) error {
		s.Operations["xfriend"] = operation{ID: "stale", State: "waiting", Deadline: time.Now().Add(-time.Second)}
		return s.save()
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := claim(context.Background(), params{Target: "xfriend", Profile: "owner"}); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired request: %v", err)
	}
}
