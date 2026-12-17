package store

import "sync"

// Browser push subscriptions: one row per browser that asked to be told
// about calls waiting for approval. The auth secret is sealed by the caller.

type PushSub struct {
	ID          string `json:"id"`
	OwnerID     string `json:"-"`
	Endpoint    string `json:"-"`
	P256dh      string `json:"-"`
	AuthCT      string `json:"-"`
	Label       string `json:"label"`
	Approvals   bool   `json:"approvals"`
	Suggestions bool   `json:"suggestions"`
	Created     int64  `json:"created"`
	LastOK      int64  `json:"last_ok"`
	Host        string `json:"host"` // the push service's host, for the list
	EP          string `json:"ep"`   // sha256 of the endpoint (hex), so a browser can find its own
}

// MaxPushSubs caps browsers per user, so one account can't make sparekey
// send unbounded notifications.
const MaxPushSubs = 10

// PutPushSub adds a subscription or updates the one with the same endpoint.
// An endpoint belongs to one user: another user's row is never touched.
func (s *Store) PutPushSub(p *PushSub) error {
	var owner string
	err := s.DB.QueryRow(`SELECT owner_id FROM push_subs WHERE endpoint=?`, p.Endpoint).Scan(&owner)
	if err == nil {
		if owner != p.OwnerID {
			return errNotYours
		}
		_, err = s.DB.Exec(`UPDATE push_subs SET p256dh=?, auth_ct=?, label=?, approvals=?, suggestions=? WHERE endpoint=?`,
			p.P256dh, p.AuthCT, p.Label, p.Approvals, p.Suggestions, p.Endpoint)
		return err
	}
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM push_subs WHERE owner_id=?`, p.OwnerID).Scan(&n)
	if n >= MaxPushSubs {
		return errTooManySubs
	}
	if p.ID == "" {
		p.ID = NewID()
	}
	p.Created = now()
	_, err = s.DB.Exec(`INSERT INTO push_subs(id,owner_id,endpoint,p256dh,auth_ct,label,approvals,suggestions,created) VALUES(?,?,?,?,?,?,?,?,?)`,
		p.ID, p.OwnerID, p.Endpoint, p.P256dh, p.AuthCT, p.Label, p.Approvals, p.Suggestions, p.Created)
	return err
}

type pushErr string

func (e pushErr) Error() string { return string(e) }

const (
	errNotYours    = pushErr("this browser is subscribed for another user")
	errTooManySubs = pushErr("too many browsers subscribed; remove one first")
)

// PushSubs lists a user's subscriptions.
func (s *Store) PushSubs(owner string) ([]*PushSub, error) {
	rows, err := s.DB.Query(`SELECT id,owner_id,endpoint,p256dh,auth_ct,label,approvals,suggestions,created,last_ok FROM push_subs WHERE owner_id=? ORDER BY created`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*PushSub{}
	for rows.Next() {
		p := &PushSub{}
		if err := rows.Scan(&p.ID, &p.OwnerID, &p.Endpoint, &p.P256dh, &p.AuthCT, &p.Label, &p.Approvals, &p.Suggestions, &p.Created, &p.LastOK); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePushSub removes one of a user's subscriptions by id or endpoint.
func (s *Store) DeletePushSub(owner, idOrEndpoint string) error {
	_, err := s.DB.Exec(`DELETE FROM push_subs WHERE owner_id=? AND (id=? OR endpoint=?)`, owner, idOrEndpoint, idOrEndpoint)
	return err
}

// DropPushSub removes a subscription the push service says is gone.
func (s *Store) DropPushSub(id string) { s.DB.Exec(`DELETE FROM push_subs WHERE id=?`, id) }

// PushOK records a delivered notification.
func (s *Store) PushOK(id string) { s.DB.Exec(`UPDATE push_subs SET last_ok=? WHERE id=?`, now(), id) }

var expiredSeen sync.Map // credential id -> unix ms last logged

// AuditExpired logs that an expired agent key or connection was refused,
// at most once an hour per credential, so a retrying client can't flood
// the log.
// id is the agent id: the key's, or GrantAgentID of the grant.
func (s *Store) AuditExpired(owner, agent, id, what string) {
	t := now()
	if v, ok := expiredSeen.Load(id); ok && t-v.(int64) < 3_600_000 {
		return
	}
	expiredSeen.Store(id, t)
	s.AddAudit(&Audit{OwnerID: owner, Agent: AgentLabel(agent, id), AgentID: id, Service: "(sign-in)", Method: "AUTH", Path: "-", Decision: "deny", Error: what})
}
