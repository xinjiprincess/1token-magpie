package gui

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/yetone/magpie/internal/harnesslink"
)

func harnessLinkRoutes(mux *http.ServeMux, w Windows, open func(string, func(string) error) error) {
	if isWeb(w) {
		return
	}
	mux.HandleFunc("GET /api/harness-link/models", func(rw http.ResponseWriter, r *http.Request) {
		models, err := harnesslink.Catalog(r.Context())
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, models)
	})
	mux.HandleFunc("GET /api/harness-link/status", func(rw http.ResponseWriter, r *http.Request) {
		state, err := harnesslink.CurrentStatus()
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state)
	})
	mux.HandleFunc("POST /api/harness-link/connect", func(rw http.ResponseWriter, r *http.Request) {
		var selection struct {
			Targets []string `json:"targets"`
			Models  []string `json:"models"`
		}
		d := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 128<<10))
		d.DisallowUnknownFields()
		if d.Decode(&selection) != nil || d.Decode(new(json.RawMessage)) != io.EOF {
			fail(rw, harnesslink.ErrInput)
			return
		}
		launches, err := harnesslink.Prepare(r.Context(), selection.Targets, selection.Models)
		if err != nil {
			fail(rw, err)
			return
		}
		for i := range launches {
			launch := &launches[i]
			if launch.Error == "" && open(harnesslink.DeepLink(launch.Target), w.OpenURL) != nil {
				harnesslink.LaunchFailed(launch.Target, launch.ID)
				launch.Error = "HARNESS_APP_UNAVAILABLE"
			}
		}
		writeJSON(rw, launches)
	})
	mux.HandleFunc("POST /api/harness-link/connections/{id}/disconnect", func(rw http.ResponseWriter, r *http.Request) {
		if err := harnesslink.Disconnect(r.PathValue("id")); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, map[string]bool{"disconnected": true})
	})
}
