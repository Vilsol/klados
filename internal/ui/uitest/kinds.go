//go:build !release

package uitest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
)

// CustomKinds is next, serving n custom kinds more in groups of ten, with no
// objects of them: "Kind0012s" of group01.example.com and so on.
func CustomKinds(n int, next http.Handler) http.Handler {
	groupOf := func(i int) string {
		return fmt.Sprintf("group%02d.%s", i/10, []string{"example.com", "acme.io", "cert.acme.io"}[i/10%3])
	}
	groups := map[string][]any{}
	var names []string
	for i := range n {
		g := groupOf(i)
		if groups[g] == nil {
			names = append(names, g)
		}
		groups[g] = append(groups[g], map[string]any{
			"name": fmt.Sprintf("kind%04ds", i), "singularName": fmt.Sprintf("kind%04d", i), "kind": fmt.Sprintf("Kind%04d", i),
			"namespaced": i%4 != 0, "verbs": []string{"get", "list", "watch"},
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		if r.URL.Path == "/apis" {
			rec := httptest.NewRecorder()
			r.Header.Del("Accept-Encoding")
			next.ServeHTTP(rec, r)
			var list map[string]any
			if json.Unmarshal(rec.Body.Bytes(), &list) != nil {
				http.Error(w, "the list of groups is no JSON", http.StatusInternalServerError)
				return
			}
			known, _ := list["groups"].([]any)
			for _, g := range names {
				v := map[string]any{"groupVersion": g + "/v1", "version": "v1"}
				known = append(known, map[string]any{"name": g, "versions": []any{v}, "preferredVersion": v})
			}
			list["groups"] = known
			answer(list)
			return
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) < 3 || parts[0] != "apis" || groups[parts[1]] == nil {
			next.ServeHTTP(w, r)
			return
		}
		switch {
		case len(parts) == 3:
			answer(map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": parts[1] + "/v1", "resources": groups[parts[1]]})
		case r.URL.Query().Get("watch") != "":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			answer(map[string]any{"kind": "List", "apiVersion": parts[1] + "/v1", "metadata": map[string]any{"resourceVersion": "1"}, "items": []any{}})
		}
	})
}
