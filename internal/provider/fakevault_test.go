package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeMount struct {
	Type            string `json:"type"`
	Description     string `json:"description"`
	DefaultLeaseTTL int    `json:"-"`
	MaxLeaseTTL     int    `json:"-"`
}

type fakeVault struct {
	mu     sync.Mutex
	mounts map[string]*fakeMount
	data   map[string]map[string]interface{}
	tunes  []map[string]interface{}

	failWrites   map[string]bool
	failReads    map[string]bool
	failUnmounts map[string]bool
	onWrite      func(path string)
}

func newFakeVault(t *testing.T) (*fakeVault, *vaultClient) {
	t.Helper()
	fv := &fakeVault{
		mounts:       map[string]*fakeMount{},
		data:         map[string]map[string]interface{}{},
		failWrites:   map[string]bool{},
		failReads:    map[string]bool{},
		failUnmounts: map[string]bool{},
	}
	srv := httptest.NewServer(fv)
	t.Cleanup(srv.Close)
	c, err := newVaultClient(srv.URL, "test-token")
	if err != nil {
		t.Fatalf("newVaultClient: %v", err)
	}
	c.api.SetMaxRetries(0)
	return fv, c
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func parseTTL(v interface{}) int {
	s, _ := v.(string)
	if s == "" || s == "system" {
		return 0
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return -1
	}
	return int(d.Seconds())
}

func (f *fakeVault) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.Header.Get("X-Vault-Token") != "test-token" {
		writeJSON(w, http.StatusForbidden, map[string]interface{}{"errors": []string{"permission denied"}})
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/v1/")
	var body map[string]interface{}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	switch {
	case p == "sys/mounts" && r.Method == http.MethodGet:
		out := map[string]interface{}{}
		for k, m := range f.mounts {
			out[k+"/"] = map[string]interface{}{
				"type":        m.Type,
				"description": m.Description,
				"config": map[string]interface{}{
					"default_lease_ttl": m.DefaultLeaseTTL,
					"max_lease_ttl":     m.MaxLeaseTTL,
				},
			}
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"data": out})
	case strings.HasPrefix(p, "sys/mounts/") && strings.HasSuffix(p, "/tune"):
		name := strings.TrimSuffix(strings.TrimPrefix(p, "sys/mounts/"), "/tune")
		m, ok := f.mounts[name]
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]interface{}{"errors": []string{"no mount"}})
			return
		}
		f.tunes = append(f.tunes, body)
		if d, ok := body["description"].(string); ok {
			m.Description = d
		}
		if v, ok := body["default_lease_ttl"]; ok {
			m.DefaultLeaseTTL = parseTTL(v)
		}
		if v, ok := body["max_lease_ttl"]; ok {
			m.MaxLeaseTTL = parseTTL(v)
		}
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(p, "sys/mounts/"):
		name := strings.TrimPrefix(p, "sys/mounts/")
		switch r.Method {
		case http.MethodPost:
			if _, ok := f.mounts[name]; ok {
				writeJSON(w, http.StatusBadRequest, map[string]interface{}{"errors": []string{"path is already in use at " + name + "/"}})
				return
			}
			m := &fakeMount{}
			m.Type, _ = body["type"].(string)
			m.Description, _ = body["description"].(string)
			if cfg, ok := body["config"].(map[string]interface{}); ok {
				m.DefaultLeaseTTL = parseTTL(cfg["default_lease_ttl"])
				m.MaxLeaseTTL = parseTTL(cfg["max_lease_ttl"])
			}
			f.mounts[name] = m
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			if f.failUnmounts[name] {
				writeJSON(w, http.StatusInternalServerError, map[string]interface{}{"errors": []string{"unmount failed"}})
				return
			}
			delete(f.mounts, name)
			for k := range f.data {
				if strings.HasPrefix(k, name+"/") {
					delete(f.data, k)
				}
			}
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		switch r.Method {
		case http.MethodPut, http.MethodPost:
			if f.onWrite != nil {
				f.onWrite(p)
			}
			if f.failWrites[p] {
				writeJSON(w, http.StatusInternalServerError, map[string]interface{}{"errors": []string{"write failed"}})
				return
			}
			f.data[p] = body
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			if f.failReads[p] {
				writeJSON(w, http.StatusInternalServerError, map[string]interface{}{"errors": []string{"read failed"}})
				return
			}
			d, ok := f.data[p]
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]interface{}{"errors": []string{}})
				return
			}
			out := map[string]interface{}{}
			for k, v := range d {
				if k == "admin_token" {
					continue
				}
				out[k] = v
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"data": out})
		case http.MethodDelete:
			delete(f.data, p)
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
