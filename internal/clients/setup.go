package clients

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Guide is the public repository's quick start.
const Guide = "https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/docs/quickstart.md"

// Setup serves /setup (Markdown) and /setup.json on the MCP listener, so an
// agent can read how to connect to this instance. It holds nothing secret:
// no key names, users or services. url is the public MCP URL ("" derives it
// from the request); metadata is the OAuth protected-resource metadata URL
// ("" when OAuth is off).
func Setup(url, metadata string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := url
		if u == "" {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			u = scheme + "://" + r.Host + "/mcp"
		}
		h := w.Header()
		h.Set("X-Robots-Tag", "noindex")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		if strings.HasSuffix(r.URL.Path, ".json") {
			f, err := Load(u)
			if err != nil {
				http.Error(w, "setup data unavailable", 500)
				return
			}
			auth := map[string]any{"bearer": "Authorization: Bearer <agent key, starts with kh_>", "oauth": metadata != ""}
			if metadata != "" {
				auth["resource_metadata"] = metadata
			}
			h.Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"mcp_url": u, "transport": "streamable-http", "auth": auth, "guide": Guide, "checked": f.Checked, "clients": f.Clients, "more_clients": f.Others})
			return
		}
		md, err := Markdown(Page{URL: u, Instance: true, OAuth: metadata != "", Metadata: metadata})
		if err != nil {
			http.Error(w, "setup page unavailable", 500)
			return
		}
		h.Set("Content-Type", "text/markdown; charset=utf-8")
		w.Write([]byte(md))
	})
}
