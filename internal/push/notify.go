package push

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/store"
)

// Notifier sends a user's notes to every browser they subscribed.
type Notifier struct {
	S      *store.Store
	Box    *seal.Box
	V      *VAPID
	Client *http.Client // public addresses only
}

const metaKey = "vapid_key"

// Load reads the VAPID key, sealed in meta, or makes one on first run.
func Load(s *store.Store, box *seal.Box, subject string, c *http.Client) (*Notifier, error) {
	ctx := seal.Ctx{Table: "meta", Row: metaKey, Col: "v"}
	var k = new(VAPID)
	k.Subject = subject
	if v, _ := s.GetMeta(metaKey); v != "" {
		der, err := box.Open(ctx, v)
		if err != nil {
			return nil, err
		}
		if k.Key, err = ParseKey(der); err != nil {
			return nil, err
		}
	} else {
		var err error
		if k.Key, err = NewKey(); err != nil {
			return nil, err
		}
		der, _ := MarshalKey(k.Key)
		if err := s.SetMeta(metaKey, box.Seal(ctx, der)); err != nil {
			return nil, err
		}
	}
	return &Notifier{S: s, Box: box, V: k, Client: c}, nil
}

func authCtx(owner, endpoint string) seal.Ctx {
	return seal.Ctx{Owner: owner, Table: "push_subs", Row: endpoint, Col: "auth"}
}

// Subscribe stores a browser's subscription for owner.
func (n *Notifier) Subscribe(owner, endpoint, p256dh, auth, label string, approvals, suggestions bool) (*store.PushSub, error) {
	if err := CheckEndpoint(endpoint); err != nil {
		return nil, err
	}
	pk, err1 := Decode(p256dh)
	a, err2 := Decode(auth)
	if err1 != nil || err2 != nil || len(pk) != 65 || len(a) != 16 {
		return nil, errors.New("the browser sent malformed subscription keys")
	}
	if r := []rune(label); len(r) > 60 {
		label = string(r[:60])
	}
	p := &store.PushSub{OwnerID: owner, Endpoint: endpoint, P256dh: b64.EncodeToString(pk), AuthCT: n.Box.Seal(authCtx(owner, endpoint), a),
		Label: label, Approvals: approvals, Suggestions: suggestions}
	return p, n.S.PutPushSub(p)
}

// message is what the service worker gets.
type message struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	Tag   string `json:"tag,omitempty"`
	URL   string `json:"url,omitempty"`
	// Approval is the id of a waiting call; Whole says the note shows the
	// whole call, so the notification may offer Allow, not just Open.
	Approval string `json:"approval,omitempty"`
	Whole    bool   `json:"whole,omitempty"`
}

// Notify sends note to owner's browsers that want its kind. Errors are
// logged, never returned: a notification is best effort.
func (n *Notifier) Notify(owner string, note core.Note) {
	subs, err := n.S.PushSubs(owner)
	if err != nil || len(subs) == 0 {
		return
	}
	// With a passkey, Allow needs the device, which a notification button
	// can't ask for: offer Open instead.
	whole := note.Whole && note.Kind == "approval" && !n.S.HasPasskeys(owner)
	msg, _ := json.Marshal(message{Title: trim(note.Title, 120), Body: trim(note.Body, core.NoteBodyMax), Tag: note.Tag, URL: note.URL,
		Approval: note.Approval, Whole: whole})
	for _, s := range subs {
		if (note.Kind == "approval" && !s.Approvals) || (note.Kind == "suggestion" && !s.Suggestions) {
			continue
		}
		n.send(s, msg, note.Tag)
	}
}

// Test sends a test message to one of owner's browsers, or all of them.
func (n *Notifier) Test(owner, id string) (int, error) {
	subs, err := n.S.PushSubs(owner)
	if err != nil {
		return 0, err
	}
	msg, _ := json.Marshal(message{Title: "sparekey notifications work", Body: "You'll get a note here when a call waits for your approval.", Tag: "test", URL: "/#/approvals"})
	sent := 0
	var last error
	for _, s := range subs {
		if id != "" && s.ID != id {
			continue
		}
		if last = n.send(s, msg, "test"); last == nil {
			sent++
		}
	}
	if sent == 0 && last != nil {
		return 0, last
	}
	return sent, nil
}

func (n *Notifier) send(s *store.PushSub, msg []byte, topic string) error {
	auth, err := n.Box.Open(authCtx(s.OwnerID, s.Endpoint), s.AuthCT)
	if err != nil {
		return err
	}
	pk, _ := Decode(s.P256dh)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err = n.V.Send(ctx, n.Client, Sub{Endpoint: s.Endpoint, P256dh: pk, Auth: auth}, msg, topic, time.Duration(core.AskTimeout))
	switch {
	case errors.Is(err, ErrGone):
		n.S.DropPushSub(s.ID)
	case err != nil:
		host := ""
		if u, e := url.Parse(s.Endpoint); e == nil {
			host = u.Host
		}
		log.Printf("sparekey: push to %s failed: %v", host, err)
	default:
		n.S.PushOK(s.ID)
	}
	return err
}

func trim(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
