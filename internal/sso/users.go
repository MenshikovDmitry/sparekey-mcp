package sso

import (
	"errors"
	"strings"

	"sparekey-mcp/internal/store"
)

var ErrDisabled = errors.New("this account is disabled in sparekey")

// Resolve finds or creates the sparekey user for a signed-in identity and
// refreshes its email and role, which follow the provider on every sign-in.
// The first sign-in with the admin email takes over the local admin user
// named bootstrap, so data from before single sign-on stays with its owner.
func Resolve(s *store.Store, cfg *Config, id *Identity, bootstrap string) (*store.User, error) {
	allowed, admin := cfg.Decide(id)
	if !allowed {
		return nil, ErrNotAllowed
	}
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
		if err := s.UpdateLogin(u.ID, id.Email, role); err != nil {
			return nil, err
		}
		u.Email, u.Role = id.Email, role
		return u, nil
	}
	if cfg.AdminEmail != "" && cfg.verified(id) && strings.EqualFold(id.Email, cfg.AdminEmail) && bootstrap != "" {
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
	return s.CreateOIDCUser(name, id.Issuer, id.Subject, id.Email, role)
}
