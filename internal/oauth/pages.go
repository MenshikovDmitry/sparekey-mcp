package oauth

import (
	"html/template"

	"net/http"
	"net/url"
	"sparekey-mcp/internal/store"
	"strings"
)

const css = `body{margin:0;font:15px/1.5 system-ui,-apple-system,Segoe UI,sans-serif;background:#0b1020;color:#e6e9f2;display:grid;place-items:center;min-height:100vh}
main{max-width:440px;margin:24px;padding:28px 30px;background:linear-gradient(155deg,#151c33,#10162a);border:1px solid rgba(120,150,255,.12);border-radius:16px;box-shadow:0 10px 40px rgba(0,0,0,.4)}
h1{font-size:20px;margin:0 0 12px}p{margin:10px 0;color:#c3c9da}b{color:#fff}.mut{color:#8b93a8;font-size:13px}
.row{display:flex;gap:10px;margin-top:20px}button{font:inherit;border-radius:10px;padding:9px 18px;border:1px solid rgba(120,150,255,.25);background:transparent;color:#e6e9f2;cursor:pointer}
button.pri{background:linear-gradient(135deg,#22d3ee,#3b82f6);border:0;color:#04111c;font-weight:650}button:focus-visible{outline:2px solid #22d3ee;outline-offset:2px}
.logo{font-weight:700;color:#22d3ee;letter-spacing:.3px;margin-bottom:14px;display:block}
fieldset{border:1px solid rgba(120,150,255,.18);border-radius:10px;margin:16px 0 10px;padding:8px 14px 10px}legend{color:#8b93a8;font-size:13px;padding:0 4px}
label{display:block;margin:4px 0;color:#c3c9da}input[type=checkbox]{accent-color:#22d3ee;margin-right:6px}label.ro{margin:6px 0 4px}
.warn{color:#fcd34d;border:1px solid rgba(252,211,77,.35);border-radius:10px;padding:8px 12px}`

func style(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write([]byte(css))
}

const head = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · sparekey</title><link rel="stylesheet" href="/oauth/style.css"><main><span class="logo">sparekey</span><h1>{{.Title}}</h1>`

var msgTmpl = template.Must(template.New("m").Parse(head + `<p>{{.Msg}}</p></main></html>`))

var consentTmpl = template.Must(template.New("c").Parse(head + `
<p><b>{{.Client}}</b> wants to use your sparekey services, signed in as <b>{{.Who}}</b>.</p>
{{if .View.Via}}<p class="mut">Its details come from <b>{{.View.Via}}</b>{{if .View.Known}}, which belongs to {{.View.Known}}{{end}}.</p>
{{else}}<p class="mut">The name above is what the app calls itself.</p>{{end}}
<p class="mut">After you choose, you go back to <b>{{.View.Return}}</b>{{if .View.Known}} ({{.View.Known}}){{end}}.</p>
{{if .View.Warn}}<p class="warn" role="alert">{{.View.Warn}}</p>{{end}}
<form method="post" action="/oauth/consent"><input type="hidden" name="id" value="{{.ID}}">
<fieldset><legend>It may use</legend>
{{range .Services}}<label><input type="checkbox" name="svc" value="{{.ID}}" checked> {{.Name}}</label>
{{end}}<label><input type="checkbox" name="later" checked> Services I add later</label>
</fieldset>
<label class="ro"><input type="checkbox" name="read_only"> Read only (GET and HEAD calls)</label>
<p class="mut">It calls APIs only where your rules allow and never sees their credentials. Disconnect it or change its services any time under Access in sparekey.</p>
<div class="row"><button class="pri" name="action" value="allow" autofocus>Allow</button><button name="action" value="deny">Cancel</button></div></form>
</main></html>`))

func secHeaders(w http.ResponseWriter, formTarget string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"+formTarget)
}

func page(w http.ResponseWriter, code int, title, msg, _ string) {
	secHeaders(w, "")
	w.WriteHeader(code)
	msgTmpl.Execute(w, map[string]string{"Title": title, "Msg": msg})
}

// consentPage asks the user to approve the client. The form posts here and
// then redirects to the client, so form-action must allow its address too
// (browsers check CSP form-action on that redirect).
func consentPage(w http.ResponseWriter, req *authReq, who, id string, svcs []*store.Service) {
	u, _ := url.Parse(req.RedirectURI)
	target := " " + u.Scheme + ":"
	if s := strings.ToLower(u.Scheme); s == "https" || s == "http" {
		target = " " + u.Scheme + "://" + u.Host
	}
	secHeaders(w, target)
	consentTmpl.Execute(w, map[string]any{"Title": "Connect " + req.ClientName + "?", "Client": req.ClientName, "Who": who,
		"ID": id, "View": describe(req), "Services": svcs})
}
