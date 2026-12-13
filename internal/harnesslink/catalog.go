package harnesslink

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/magpie/internal/gateway"
)

type Model struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group bool   `json:"group"`
}

type catalogRow struct {
	Model
	raw json.RawMessage
}

var catalogHTTP = &http.Client{
	Timeout:       8 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func currentBase() (string, error) {
	base := gateway.URL() + "/v1"
	if !localBase(base) {
		return "", ErrGateway
	}
	return base, nil
}

func localBase(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Path != "/v1" {
		return false
	}
	port, err := strconv.Atoi(u.Port())
	return err == nil && port > 0 && port <= 65535 && u.RawPath == "" && !u.ForceQuery && u.RawQuery == "" && u.Fragment == ""
}

func modelID(id string) bool {
	before, after, ok := strings.Cut(id, "/")
	return ok && before != "" && after != "" && len(id) <= 200 && id == strings.TrimSpace(id) &&
		utf8.ValidString(id) && !strings.HasSuffix(after, "/") && !strings.ContainsRune(id, '*') && !strings.ContainsFunc(id, unicode.IsControl)
}

func readCatalog(ctx context.Context, base, key string) ([]catalogRow, error) {
	if !localBase(base) {
		return nil, ErrGateway
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, ErrGateway
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := catalogHTTP.Do(req)
	if err != nil {
		return nil, ErrGateway
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || (key != "" && res.Header.Get(gateway.HarnessVersionHeader) != strconv.Itoa(Version)) {
		return nil, ErrGateway
	}
	var body struct {
		Object string            `json:"object"`
		Data   []json.RawMessage `json:"data"`
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, (16<<20)+1))
	if err != nil || len(b) > 16<<20 || json.Unmarshal(b, &body) != nil || body.Object != "list" || body.Data == nil {
		return nil, ErrGateway
	}
	rows := make([]catalogRow, 0, len(body.Data))
	seen := make(map[string]bool, len(body.Data))
	for _, raw := range body.Data {
		var item struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
			Label       string `json:"magpie_label"`
		}
		if json.Unmarshal(raw, &item) != nil || !modelID(item.ID) || seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		if item.Label == "" {
			item.Label = item.DisplayName
		}
		if item.Label == "" {
			item.Label = item.ID
		}
		group := strings.HasPrefix(item.ID, "group/") || strings.HasPrefix(item.ID, "auto/")
		rows = append(rows, catalogRow{Model{ID: item.ID, Label: item.Label, Group: group}, raw})
	}
	return rows, nil
}

func Catalog(ctx context.Context) ([]Model, error) {
	base, err := currentBase()
	if err != nil {
		return nil, err
	}
	rows, err := readCatalog(ctx, base, "")
	if err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(rows))
	for _, row := range rows {
		models = append(models, row.Model)
	}
	return models, nil
}
