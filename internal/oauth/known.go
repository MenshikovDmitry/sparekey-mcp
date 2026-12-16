package oauth

import (
	"net/url"
	"strings"
)

// Well-known MCP clients, by the host or app scheme they return to. A
// registered client names itself, so the consent page trusts the return
// address, not the name: that is where the code goes.
var knownHosts = map[string]string{
	"claude.ai":           "Claude",
	"claude.com":          "Claude",
	"chatgpt.com":         "ChatGPT",
	"chat.openai.com":     "ChatGPT",
	"www.cursor.com":      "Cursor",
	"cursor.com":          "Cursor",
	"vscode.dev":          "VS Code",
	"insiders.vscode.dev": "VS Code",
}

var knownSchemes = map[string]string{
	"cursor":          "Cursor",
	"vscode":          "VS Code",
	"vscode-insiders": "VS Code Insiders",
	"windsurf":        "Windsurf",
}

// clientView is what the consent page says about who is asking.
type clientView struct {
	Return string // where the user goes back to: a host, "this computer" or an app scheme
	Known  string // the known app that address belongs to, "" if none
	Via    string // for a metadata URL client, the host that vouches for it
	Warn   string // a warning to show, "" if none
}

func describe(req *authReq) clientView {
	var v clientView
	if isCIMD(req.ClientID) {
		if u, err := url.Parse(req.ClientID); err == nil {
			v.Via = u.Host
		}
	}
	u, err := url.Parse(req.RedirectURI)
	if err != nil {
		v.Warn = "sparekey could not read this app's return address."
		return v
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname())
	switch {
	case scheme == "http" || (scheme == "https" && (host == "localhost" || host == "127.0.0.1" || host == "::1")):
		v.Return = "an app on this computer (" + u.Host + ")"
	case scheme == "https":
		v.Return, v.Known = u.Host, knownHosts[host]
		if v.Known == "" {
			v.Warn = "sparekey does not know " + u.Host + ". Allow only if you just started this from an app you trust; otherwise choose Cancel."
		}
	default:
		v.Return, v.Known = scheme+"://", knownSchemes[scheme]
		if v.Known == "" {
			v.Return = "the app that opens " + scheme + ":// links"
		}
	}
	return v
}
