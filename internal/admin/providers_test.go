package admin

import "testing"

func TestResolveProvider(t *testing.T) {
	for _, c := range []struct {
		name, icon, issuer, wantName, wantIcon string
		ok                                     bool
	}{
		{"Authentik", "", "https://auth.example.com/application/o/sparekey/", "Authentik", "authentik", true},
		{"", "", "https://auth.example.com/application/o/sparekey/", "Authentik", "authentik", true},
		{"", "", "https://accounts.google.com", "Google", "google", true},
		{"", "", "https://login.microsoftonline.com/x/v2.0", "Microsoft", "microsoft", true},
		{"Entra ID", "", "https://login.microsoftonline.com/x/v2.0", "Entra ID", "microsoft", true},
		{"", "", "https://sso.example.com/realms/main", "Keycloak", "keycloak", true},
		{"", "", "https://id.example.com", "id.example.com", "", true},
		{"Company SSO", "", "https://example.okta.com", "Company SSO", "okta", true},
		{"Company SSO", "okta", "https://id.example.com", "Company SSO", "okta", true},
		{"", "OKTA", "https://id.example.com", "Okta", "okta", true},
		{"Home", "none", "https://auth.example.com/application/o/x/", "Home", "", true},
		{"Home", "nope", "https://id.example.com", "Home", "", false},
		{"", "", "", "your identity provider", "", true},
	} {
		n, i, ok := ResolveProvider(c.name, c.icon, c.issuer)
		if n != c.wantName || i != c.wantIcon || ok != c.ok {
			t.Errorf("ResolveProvider(%q, %q, %q) = %q, %q, %v; want %q, %q, %v", c.name, c.icon, c.issuer, n, i, ok, c.wantName, c.wantIcon, c.ok)
		}
	}
}

func TestProviderIconsWellFormed(t *testing.T) {
	for k, ic := range providerIcons {
		if ic.Title == "" || len(ic.Paths) == 0 {
			t.Errorf("%s: empty", k)
		}
		for _, p := range ic.Paths {
			if p.D == "" || len(p.Fill) != 7 || p.Fill[0] != '#' {
				t.Errorf("%s: bad path %+v", k, p)
			}
		}
	}
}
