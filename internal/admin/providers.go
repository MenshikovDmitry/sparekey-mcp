package admin

import (
	"net/url"
	"sort"
	"strings"
)

// The sign-in button names the identity provider and shows its logo.
// The logos (provider_icons.go) are small SVG paths on a 24×24 grid.

type iconPath struct {
	D    string `json:"d"`
	Fill string `json:"fill"`
}

type providerIcon struct {
	Title string     `json:"title"`
	Paths []iconPath `json:"paths"`
}

// ProviderIcons lists the logo names SPAREKEY_OIDC_PROVIDER_ICON accepts.
func ProviderIcons() []string {
	out := make([]string, 0, len(providerIcons))
	for k := range providerIcons {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// issuerHints maps a piece of the issuer URL to a logo, for when no name or
// icon is set.
var issuerHints = []struct{ part, icon string }{
	{"accounts.google.com", "google"}, {"login.microsoftonline.com", "microsoft"}, {"appleid.apple.com", "apple"},
	{"github.com", "github"}, {"gitlab.com", "gitlab"}, {".okta.com", "okta"}, {".oktapreview.com", "okta"},
	{".auth0.com", "auth0"}, {"cloudflareaccess.com", "cloudflare"},
	{"/application/o/", "authentik"}, {"/realms/", "keycloak"},
	{"authentik", "authentik"}, {"keycloak", "keycloak"}, {"authelia", "authelia"},
	{"forgejo", "forgejo"}, {"gitea", "gitea"}, {"gitlab", "gitlab"}, {"nextcloud", "nextcloud"},
}

// ResolveProvider picks the name and logo for the sign-in button. icon is
// SPAREKEY_OIDC_PROVIDER_ICON ("" to guess, "none" for the generic key);
// name is SPAREKEY_OIDC_PROVIDER_NAME. The logo is guessed from the name,
// then from the issuer; the name falls back to the logo's title, then to
// the issuer's host. ok is false when icon names no known logo.
func ResolveProvider(name, icon, issuer string) (string, string, bool) {
	name, icon = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(icon))
	ok := true
	switch {
	case icon == "none":
		icon = ""
	case icon != "":
		if _, known := providerIcons[icon]; !known {
			icon, ok = "", false
		}
	default:
		key := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(name))
		if _, known := providerIcons[key]; known {
			icon = key
		} else if key == "entra" || key == "entraid" || key == "azuread" || key == "azure" {
			icon = "microsoft"
		} else {
			l := strings.ToLower(issuer)
			for _, h := range issuerHints {
				if strings.Contains(l, h.part) {
					icon = h.icon
					break
				}
			}
		}
	}
	if name == "" {
		if icon != "" {
			name = providerIcons[icon].Title
		} else if u, err := url.Parse(issuer); err == nil && u.Hostname() != "" {
			name = u.Hostname()
		} else {
			name = "your identity provider"
		}
	}
	return name, icon, ok
}

func (s *Server) ssoButton() map[string]any {
	out := map[string]any{"name": s.SSOName}
	if ic, ok := providerIcons[s.SSOIcon]; ok {
		out["icon"] = ic
	}
	return out
}
