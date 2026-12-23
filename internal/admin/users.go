package admin

import (
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"time"

	"sparekey-mcp/internal/sso"
	"sparekey-mcp/internal/store"
)

func (s *Server) authConfig(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"sso": s.SSO != nil, "local": s.LocalLogin}
	if s.SSO != nil {
		out["provider"] = s.ssoButton()
		out["signup"] = s.SSO.Cfg.Mode()
	}
	writeJSON(w, 200, out)
}

const ssoCookie = "kh_sso"

// ssoLogin sends the browser to the identity provider.
func (s *Server) ssoLogin(w http.ResponseWriter, r *http.Request) {
	if s.SSO == nil {
		page(w, 404, "Single sign-on is not set up", "Set SPAREKEY_OIDC_ISSUER and the related settings to turn it on.")
		return
	}
	// An invite link carries its token through the provider's sign-in.
	invite := r.URL.Query().Get("invite")
	if invite != "" && (len(invite) > 100 || !s.E.S.InviteOK(sso.InviteHash(invite))) {
		page(w, 400, "Invite link not valid", sso.ErrInvite.Error()+".")
		return
	}
	u, binding, err := s.SSO.Start(r.Context(), s.PublicURL+"/auth/callback", invite)
	if err != nil {
		log.Printf("sso: %v", err)
		page(w, 502, "Sign-in is unavailable", err.Error())
		return
	}
	// Lax, so it comes back on the provider's redirect, which is a
	// cross-site navigation.
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: binding, Path: "/auth/", HttpOnly: true, Secure: s.secure(r),
		SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request) {
	if s.SSO == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: "", Path: "/auth/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	if e := q.Get("error"); e != "" {
		page(w, 400, "Sign-in was not completed", "The identity provider said: "+e+" "+q.Get("error_description"))
		return
	}
	c, _ := r.Cookie(ssoCookie)
	binding := ""
	if c != nil {
		binding = c.Value
	}
	id, data, err := s.SSO.Finish(r.Context(), q.Get("state"), q.Get("code"), binding)
	if err != nil {
		log.Printf("sso: %v", err)
		page(w, 400, "Sign-in failed", err.Error())
		return
	}
	invite, _ := data.(string)
	u, err := sso.Resolve(s.E.S, &s.SSO.Cfg, id, s.BootstrapUser, invite)
	if err != nil {
		if errors.Is(err, sso.ErrNotAllowed) || errors.Is(err, sso.ErrDisabled) {
			log.Printf("sso: refused %s (%s): %v", id.Email, id.Subject, err)
			msg := err.Error() + ". Ask the sparekey admin to let you in."
			if errors.Is(err, sso.ErrNeedInvite) || errors.Is(err, sso.ErrInvite) {
				msg = err.Error() + "."
			}
			page(w, 403, "No access", msg)
			return
		}
		log.Printf("sso: %v", err)
		page(w, 500, "Sign-in failed", "sparekey could not save your account; see the server log.")
		return
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		log.Printf("sso: %v", err)
		page(w, 500, "Sign-in failed", "sparekey could not save your sign-in; see the server log.")
		return
	}
	// The session cookie is SameSite=Strict, and browsers don't send it on
	// a redirect chain that began on the provider's site. A page that moves
	// on by itself starts a same-site navigation instead.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=/"><title>sparekey</title><p>Signed in. <a href="/">Continue</a></p>`))
}

var pageTmpl = template.Must(template.New("p").Parse(`<!doctype html><html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Title}} · sparekey</title>
<link rel="stylesheet" href="/app.css"><link rel="icon" href="/favicon.svg" type="image/svg+xml">
<main><div class="panel msg"><h1>{{.Title}}</h1><p>{{.Msg}}</p><p><a href="/">Back to sparekey</a></p></div></main></html>`))

func page(w http.ResponseWriter, code int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	pageTmpl.Execute(w, map[string]string{"Title": title, "Msg": msg})
}

func (s *Server) adminOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u := s.me(r); u == nil || u.Role != store.RoleAdmin {
			fail(w, 403, errors.New("admins only"))
			return
		}
		h(w, r)
	}
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.E.S.Users()
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, us)
}

// target is the user named in the path; an admin can't lock themself out.
func (s *Server) target(w http.ResponseWriter, r *http.Request) *store.User {
	id := r.PathValue("id")
	if id == s.me(r).ID {
		fail(w, 400, errors.New("you can't do that to your own account"))
		return nil
	}
	u, err := s.E.S.UserByID(id)
	if err != nil || u == nil {
		fail(w, 404, errors.New("no such user"))
		return nil
	}
	return u
}

func (s *Server) disableUser(w http.ResponseWriter, r *http.Request) {
	if u := s.target(w, r); u != nil {
		if err := s.E.S.SetUserDisabled(u.ID, true); err != nil {
			fail(w, 500, err)
			return
		}
		s.dropSessions(u.ID)
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

func (s *Server) enableUser(w http.ResponseWriter, r *http.Request) {
	if u := s.target(w, r); u != nil {
		if err := s.E.S.SetUserDisabled(u.ID, false); err != nil {
			fail(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

// signOutUser ends someone's admin UI sign-ins and connected apps, e.g.
// after they were taken out of the identity provider's group: they can't
// sign in again then. Their agent keys keep working; Disable stops those.
func (s *Server) signOutUser(w http.ResponseWriter, r *http.Request) {
	if u := s.target(w, r); u != nil {
		if err := s.E.S.SignOutUser(u.ID); err != nil {
			fail(w, 500, err)
			return
		}
		log.Printf("admin: %s signed out %s", s.me(r).Name, u.Name)
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	u := s.target(w, r)
	if u == nil {
		return
	}
	svcs, _ := s.E.S.Services(u.ID)
	if err := s.E.S.DeleteUser(u.ID); err != nil {
		fail(w, 500, err)
		return
	}
	for _, v := range svcs {
		s.E.P.Forget(v.ID)
	}
	s.dropSessions(u.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) dropSessions(user string) {
	if err := s.E.S.DeleteUserUISessions(user); err != nil {
		log.Printf("sessions: %v", err)
	}
}

// listGrants shows the MCP clients the user connected with OAuth.
func (s *Server) listGrants(w http.ResponseWriter, r *http.Request) {
	gs, err := s.E.S.Grants(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	out := make([]grantView, len(gs))
	for i, g := range gs {
		out[i] = grantView{g, appOf(g.ClientName, g.Redirects)}
	}
	writeJSON(w, 200, out)
}

func (s *Server) revokeGrant(w http.ResponseWriter, r *http.Request) {
	if err := s.E.S.RevokeGrant(s.owner(r), r.PathValue("id")); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// putGrantAccess edits a connected app's access the same way as an agent
// key's: all services or a list, and read-only.
func (s *Server) putGrantAccess(w http.ResponseWriter, r *http.Request) {
	var in struct {
		All      bool     `json:"all"`
		Services []string `json:"services"`
		ReadOnly bool     `json:"read_only"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	var svcs []string
	if !in.All {
		svcs = append([]string{}, in.Services...)
	}
	if err := s.E.S.SetGrantAccess(s.owner(r), r.PathValue("id"), svcs, in.ReadOnly); err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// oauthState tells the UI whether apps can sign in, and why not.
func (s *Server) oauthState(w http.ResponseWriter, r *http.Request) {
	reason := s.OAuthReason
	if !s.OAuthEnabled && reason == "" {
		reason = "SPAREKEY_MCP_PUBLIC_URL and single sign-on are not both set"
	}
	paused, _ := s.E.S.GetMeta(store.OAuthPausedKey)
	writeJSON(w, 200, map[string]any{"enabled": s.OAuthEnabled, "reason": reason, "issuer": s.OAuthIssuer,
		"client_metadata": s.OAuthCIMD, "paused": paused == "1"})
}

// setOAuthPaused stops or resumes new app sign-ins. Connected apps keep working.
func (s *Server) setOAuthPaused(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paused bool `json:"paused"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	v := ""
	if in.Paused {
		v = "1"
	}
	if err := s.E.S.SetMeta(store.OAuthPausedKey, v); err != nil {
		fail(w, 500, err)
		return
	}
	log.Printf("oauth: new app sign-ins %s by %s", map[bool]string{true: "paused", false: "resumed"}[in.Paused], s.me(r).Name)
	writeJSON(w, 200, map[string]bool{"paused": in.Paused})
}

// disconnectAll revokes every connected app of every user.
func (s *Server) disconnectAll(w http.ResponseWriter, r *http.Request) {
	n, err := s.E.S.RevokeAllGrants()
	if err != nil {
		fail(w, 500, err)
		return
	}
	log.Printf("oauth: %s disconnected all apps (%d)", s.me(r).Name, n)
	writeJSON(w, 200, map[string]int64{"disconnected": n})
}

// ---- invites (invite and open sign-up modes) ----

// InviteTTL is how long an invite link works.
const InviteTTL = 7 * 24 * time.Hour

func (s *Server) inviteMode() bool {
	return s.SSO != nil && s.SSO.Cfg.Mode() != sso.SignupGroups
}

func (s *Server) listInvites(w http.ResponseWriter, r *http.Request) {
	if !s.inviteMode() {
		writeJSON(w, 200, []store.Invite{})
		return
	}
	list, err := s.E.S.Invites()
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, list)
}

// createInvite makes a single-use sign-up link. Only the link holds the
// token; sparekey keeps its hash.
func (s *Server) createInvite(w http.ResponseWriter, r *http.Request) {
	if !s.inviteMode() {
		fail(w, 400, errors.New("invite links work with SPAREKEY_SIGNUP=invite or open; in groups mode the identity provider's groups decide who joins"))
		return
	}
	tok := rnd()
	inv, err := s.E.S.AddInvite(sso.InviteHash(tok), s.me(r).Name, InviteTTL)
	if err != nil {
		fail(w, 400, err)
		return
	}
	log.Printf("admin: %s made an invite link (%s)", s.me(r).Name, inv.ID)
	writeJSON(w, 200, map[string]any{"invite": inv, "url": s.PublicURL + "/auth/login?invite=" + url.QueryEscape(tok)})
}

func (s *Server) deleteInvite(w http.ResponseWriter, r *http.Request) {
	if err := s.E.S.DeleteInvite(r.PathValue("id")); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
