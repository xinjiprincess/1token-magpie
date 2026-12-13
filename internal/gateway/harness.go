package gateway

import (
	"net/http"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// HarnessVersionHeader is sent only on an authenticated desktop catalog request.
const HarnessVersionHeader = "X-Magpie-Harness-Version"

// harnessGuard shares the gateway's normal catalog and chat routes, while a
// desktop connection's credential never falls back to unkeyed loopback access.
func harnessGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys := callerKeys(r)
		i := slices.IndexFunc(keys, access.HarnessSecret)
		if i < 0 {
			next.ServeHTTP(w, r)
			return
		}
		// The general gateway may trust a proxy or treat a WSL peer as local.
		// These credentials belong to native desktop programs on this host.
		forwarded := slices.ContainsFunc(forwardHeaders, func(h string) bool { return r.Header.Get(h) != "" })
		// Node's native fetch sends Sec-Fetch-Mode even from Xbot's backend.
		browser := r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || strings.HasPrefix(r.UserAgent(), "Mozilla/")
		if !local(r) || forwarded || browser || !loopbackHost(r.Host) {
			writeError(w, provider.Chat, http.StatusForbidden, "This desktop connection requires a direct local gateway request")
			return
		}
		secret := keys[i]
		bearer, value, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
		if !ok || !strings.EqualFold(bearer, "Bearer") || value != secret || len(keys) != 1 {
			writeError(w, provider.Chat, http.StatusUnauthorized, "Use the desktop connection key as a bearer token")
			return
		}
		who, err := access.Check(secret)
		if err != nil || !who.Harness || len(who.Models) == 0 {
			writeError(w, provider.Chat, http.StatusUnauthorized, "This desktop connection key is no longer enabled")
			return
		}
		models := r.Method == http.MethodGet && r.URL.Path == "/v1/models"
		chat := r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions"
		if (!models && !chat) || r.URL.RawQuery != "" {
			writeError(w, provider.Chat, http.StatusForbidden, "This desktop connection key can only list and chat with its selected models")
			return
		}
		if chat && !who.Expires.IsZero() {
			writeError(w, provider.Chat, http.StatusForbidden, "Complete the desktop connection before starting a chat")
			return
		}
		if models {
			w.Header().Set(HarnessVersionHeader, "1")
			w.Header().Set("Cache-Control", "no-store")
		}
		r = r.Clone(access.WithIdentity(r.Context(), who))
		r.Header.Set("Authorization", "Bearer "+Token)
		r.Header.Del("X-Api-Key")
		r.Header.Del("X-Goog-Api-Key")
		next.ServeHTTP(w, r)
	})
}
