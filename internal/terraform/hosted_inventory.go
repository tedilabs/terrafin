package terraform

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Only an explicit null relationship with read permission proves absence.
// A 404 on current-state-version can also indicate denied access.
type stateReference struct {
	ID    string
	empty bool
}

func (s *stateReference) UnmarshalJSON(b []byte) error {
	s.empty = string(b) == "null"
	type reference stateReference
	return json.Unmarshal(b, (*reference)(s))
}

type hostedVersion struct {
	ID         string
	Attributes struct {
		Serial               *int64
		MD5, SHA256, Lineage string
		Download             string `json:"hosted-state-download-url"`
	}
}

func (r *Discovery) hostedSource(ctx context.Context, t Target) (StateSource, error) {
	h := r.host
	if h.client == nil {
		return StateSource{}, errStateAccess
	}
	ws, ok := r.listed[t.Key]
	if !ok {
		var err error
		ws, err = h.verify(ctx, t)
		if err != nil {
			return StateSource{}, errStateAccess
		}
	}
	if !ws.Attributes.Permissions.Read || ws.ID != t.ServerID || ws.Attributes.Execution != "local" {
		return StateSource{}, errors.New("state read permission required")
	}
	if ws.Relationships.State.Data.empty {
		return StateSource{Key: t.Key, Empty: true}, nil
	}
	var doc struct{ Data hostedVersion }
	if err := h.request(ctx, http.MethodGet, "workspaces/"+url.PathEscape(ws.ID)+"/current-state-version", &doc); err != nil {
		return StateSource{}, errStateAccess
	}
	a := doc.Data.Attributes
	if doc.Data.ID == "" || a.Serial == nil || *a.Serial < 0 {
		return StateSource{}, errStateFormat
	}
	u, err := url.Parse(a.Download)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return StateSource{}, errStateAccess
	}
	// Signed URLs expire. Only stable fields belong in the validator.
	version, _ := json.Marshal([]any{doc.Data.ID, *a.Serial, a.Lineage, a.MD5, a.SHA256})
	return StateSource{Key: t.Key, Version: string(version), Read: func(ctx context.Context) (Inventory, error) {
		if err := ctx.Err(); err != nil {
			return Inventory{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Download, nil)
		if err != nil {
			return Inventory{}, errStateAccess
		}
		// Only the API's own endpoint for this version needs the token.
		// Direct storage URLs carry their own authorization.
		hostedPath := "/api/state-versions/" + url.PathEscape(doc.Data.ID) + "/hosted_state"
		if strings.EqualFold(u.Host, h.config.Host) && u.EscapedPath() == hostedPath {
			req.Header.Set("Authorization", "Bearer "+h.token)
		}
		client := *h.client
		client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if len(via) > 4 || next.URL.Scheme != "https" || next.URL.User != nil {
				return http.ErrUseLastResponse
			}
			// Go can forward credentials to subdomains on redirect. A
			// Referer can also disclose the previous signed URL.
			next.Header.Del("Authorization")
			next.Header.Del("Referer")
			return nil
		}
		resp, err := client.Do(req)
		if err != nil {
			return Inventory{}, errStateAccess
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return Inventory{}, errStateAccess
		}
		var body io.Reader = resp.Body
		sum := md5.New()
		if a.MD5 != "" {
			body = io.TeeReader(body, sum)
		}
		idx, err := readInventory(ctx, body)
		if err != nil {
			return Inventory{}, err
		}
		if idx.Serial != *a.Serial || a.Lineage != "" && a.Lineage != idx.Lineage ||
			a.MD5 != "" && !strings.EqualFold(a.MD5, fmt.Sprintf("%x", sum.Sum(nil))) ||
			a.SHA256 != "" && !strings.EqualFold(a.SHA256, idx.Hash) {
			return Inventory{}, errStateChanged
		}
		return idx, nil
	}}, nil
}
