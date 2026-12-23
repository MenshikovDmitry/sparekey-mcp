package sso

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"sync"
	"time"

	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/store"
)

var ErrDisabled = errors.New("this account is disabled in sparekey")

// refusal is a reason someone can't sign in that is still ErrNotAllowed
// for callers, with a clearer message.
type refusal string

func (r refusal) Error() string        { return string(r) }
func (r refusal) Is(target error) bool { return target == ErrNotAllowed }

var (
	ErrNeedInvite = refusal("this account isn't a sparekey user yet; ask the admin for an invite link")
	ErrInvite     = refusal("this invite link was already used or has expired; ask the admin for a new one")
)

// InviteHash is how an invite token is stored and looked up.
func InviteHash(token string) string {
	h := sha256.Sum256([]byte("invite:" + token))
	return hex.EncodeToString(h[:])
}

// Resolve finds or creates the sparekey user for a signed-in identity and
// refreshes its email and role, which follow the provider on every sign-in.
// Who may become a user depends on the sign-up mode; invite is the token
// from an invite link ("" without one). In groups mode an existing user
// whose groups no longer allow them is marked lost, which ends their
// sign-ins, connected apps and agent keys. The first sign-in with an admin
// email takes over the local admin user named bootstrap, so data from
// before single sign-on stays with its owner.
func Resolve(s *store.Store, cfg *Config, id *Identity, bootstrap, invite string) (*store.User, error) {
	allowed, admin := cfg.Decide(id)
	role := store.RoleUser
	if admin {
		role = store.RoleAdmin
	}
	u, err := s.UserByOIDC(id.Issuer, id.Subject)
	if err != nil {
		return nil, err
	}
	if u != nil {
		if u.Disabled {
			return nil, ErrDisabled
		}
		if cfg.Mode() == SignupGroups && !allowed {
			if !u.Lost {
				log.Printf("sso: %s is no longer in an allowed group; ending their access", u.Name)
				if err := s.SetUserLost(u.ID, true); err != nil {
					return nil, err
				}
			}
			return nil, ErrNotAllowed
		}
		if err := s.UpdateLogin(u.ID, id.Email, role); err != nil {
			return nil, err
		}
		u.Email, u.Role, u.Lost = id.Email, role, false
		return u, nil
	}
	// A new user: the sign-up rule decides.
	useInvite := false
	switch cfg.Mode() {
	case SignupGroups:
		if !allowed {
			return nil, ErrNotAllowed
		}
	case SignupInvite:
		if !admin {
			if invite == "" {
				return nil, ErrNeedInvite
			}
			if !s.InviteOK(InviteHash(invite)) {
				return nil, ErrInvite
			}
			useInvite = true
		}
	case SignupOpen:
	default:
		return nil, ErrNotAllowed
	}
	if cfg.adminEmail(id) && bootstrap != "" {
		b, err := s.UserByName(bootstrap)
		if err != nil {
			return nil, err
		}
		if b != nil && !b.SSO {
			if b.Disabled {
				return nil, ErrDisabled
			}
			if err := s.LinkOIDC(b.ID, id.Issuer, id.Subject, id.Email, role); err != nil {
				return nil, err
			}
			b.Email, b.Role, b.SSO = id.Email, role, true
			return b, nil
		}
	}
	name := id.Username
	if name == "" {
		name = id.Email
	}
	if name == "" {
		name = id.Subject
	}
	nu, err := s.CreateOIDCUser(name, id.Issuer, id.Subject, id.Email, role)
	if err != nil {
		return nil, err
	}
	if useInvite {
		// One use only: if another sign-up took the link first, undo.
		if err := s.UseInvite(InviteHash(invite), nu.ID); err != nil {
			s.DeleteUser(nu.ID)
			return nil, ErrInvite
		}
		log.Printf("sso: %s joined with an invite link", nu.Name)
	}
	return nu, nil
}

// SignIn resolves the identity and keeps the provider's refresh token for
// rechecks.
func (p *Provider) SignIn(s *store.Store, id *Identity, bootstrap, invite string) (*store.User, error) {
	u, err := Resolve(s, &p.Cfg, id, bootstrap, invite)
	if err != nil {
		return nil, err
	}
	if p.Box != nil && id.RefreshToken != "" {
		if err := s.SetIDPRefresh(u.ID, p.Box.Seal(rtCtx(u.ID), []byte(id.RefreshToken))); err != nil {
			log.Printf("sso: keeping the provider's refresh token: %v", err)
		}
	} else if p.Box != nil && p.Cfg.Mode() == SignupGroups && !p.warned.Swap(true) {
		log.Printf("sso: the identity provider sent no refresh token, so sparekey only sees group changes at the next sign-in; allow the offline_access scope for sparekey in the provider")
	}
	return u, nil
}

func rtCtx(user string) seal.Ctx {
	return seal.Ctx{Owner: user, Table: "users", Row: user, Col: "idp_refresh"}
}

// RecheckEvery is how often the background check asks the provider again.
const RecheckEvery = time.Hour

var userLocks sync.Map // user id -> *sync.Mutex: one recheck at a time, as refresh tokens rotate

// Recheck asks the provider again about a user signed in with single
// sign-on, when the last answer is older than fresh. The user's email and
// role follow the answer; when the provider no longer lets them in (in
// groups mode: not in an allowed group, in every mode: account gone), they
// are marked lost and ErrNotAllowed comes back. Without a stored refresh
// token, or when the provider can't be reached, nothing changes.
func (p *Provider) Recheck(ctx context.Context, s *store.Store, user string, fresh time.Duration) error {
	if p == nil || p.Box == nil {
		return nil
	}
	l, _ := userLocks.LoadOrStore(user, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	ct, checked, err := s.IDPRefresh(user)
	if err != nil || ct == "" || time.Since(time.UnixMilli(checked)) < fresh {
		return nil
	}
	u, err := s.UserByID(user)
	if err != nil || u == nil || !u.SSO {
		return nil
	}
	if !u.Active() {
		return ErrNotAllowed
	}
	rt, err := p.Box.Open(rtCtx(user), ct)
	if err != nil {
		log.Printf("sso: recheck %s: %v", u.Name, err)
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	id, next, err := p.refresh(ctx, string(rt), u.OIDCSub)
	if errors.Is(err, errGone) {
		log.Printf("sso: the identity provider no longer accepts %s; ending their access until they sign in again", u.Name)
		s.SetIDPRefresh(user, "")
		s.SetUserLost(user, true)
		return ErrNotAllowed
	}
	if err != nil {
		log.Printf("sso: recheck %s: %v (access unchanged)", u.Name, err)
		return nil
	}
	if next != "" {
		if err := s.SetIDPRefresh(user, p.Box.Seal(rtCtx(user), []byte(next))); err != nil {
			log.Printf("sso: recheck %s: %v", u.Name, err)
		}
	}
	allowed, admin := p.Cfg.Decide(id)
	if p.Cfg.Mode() == SignupGroups && !allowed {
		log.Printf("sso: %s is no longer in an allowed group; ending their access", u.Name)
		s.SetUserLost(user, true)
		return ErrNotAllowed
	}
	role := store.RoleUser
	if admin {
		role = store.RoleAdmin
	}
	if role != u.Role {
		log.Printf("sso: %s is now %s", u.Name, role)
	}
	return s.SetIDPChecked(user, id.Email, role)
}

// Sweep rechecks every user whose last check is older than RecheckEvery,
// so removals reach agent keys and sign-ins that make no refresh.
func (p *Provider) Sweep(ctx context.Context, s *store.Store) {
	ids, err := s.RecheckDue(RecheckEvery)
	if err != nil {
		log.Printf("sso: recheck: %v", err)
		return
	}
	for _, id := range ids {
		p.Recheck(ctx, s, id, RecheckEvery)
	}
}
