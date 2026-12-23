package sso

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"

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
// from an invite link ("" without one). In groups mode the groups are
// checked at every sign-in. The first sign-in with an admin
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
			return nil, ErrNotAllowed
		}
		if err := s.UpdateLogin(u.ID, id.Email, role); err != nil {
			return nil, err
		}
		u.Email, u.Role = id.Email, role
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
