// Package wabridge connects WhatsApp numbers to Libredesk by QR code, inside
// the Kuraka binary. Each number is a WhatsApp linked device (whatsmeow) that
// Libredesk sees as a WhatsApp Cloud API inbox: the bridge answers the Graph
// API calls Libredesk makes (see graph.go) and posts what the number receives
// to the inbox's Cloud API webhook (see events.go).
package wabridge

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	_ "modernc.org/sqlite"

	"github.com/InkaNode/kuraka/internal/auth"
	kstore "github.com/InkaNode/kuraka/internal/store"
)

// Pairing states of a channel, as the panel API reports them.
const (
	StatusPairing    = "pairing"    // waiting for the QR code to be scanned
	StatusConnecting = "connecting" // paired, reaching WhatsApp
	StatusConnected  = "connected"
	StatusLoggedOut  = "logged_out" // not paired: the QR code expired, or the phone unlinked it
)

// ErrNotFound is returned for a channel the bridge does not know.
var ErrNotFound = errors.New("wabridge: channel not found")

// DBPath is the session database, next to Kuraka's own.
func DBPath(kurakaDB string) string { return filepath.Join(filepath.Dir(kurakaDB), "whatsapp.db") }

type session struct {
	id            int64
	ch            kstore.WAChannel // InboxID and JID change; read them with the accessors
	token, secret string

	mu     sync.Mutex
	status string
	qr     string
	cli    *whatsmeow.Client
	lids   map[string]bool // contacts WhatsApp only identified by a LID

	refs *refCache
	jobs chan func()
	done chan struct{}
}

func (s *session) client() *whatsmeow.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cli
}

func (s *session) inboxID() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ch.InboxID
}

func (s *session) setState(status, qr string) {
	s.mu.Lock()
	s.status, s.qr = status, qr
	s.mu.Unlock()
}

// display is the paired number, or empty before pairing.
func (s *session) display() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if jid, err := types.ParseJID(s.ch.JID); err == nil {
		return jid.User
	}
	return ""
}

// enqueue runs fn after the session's earlier jobs, so a message always
// reaches Libredesk before its statuses.
func (s *session) enqueue(fn func()) bool {
	select {
	case s.jobs <- fn:
		return true
	default:
		return false
	}
}

func (s *session) run(ctx context.Context) {
	for {
		select {
		case fn := <-s.jobs:
			fn()
		case <-s.done:
			return
		case <-ctx.Done():
			return
		}
	}
}

// Bridge owns the WhatsApp sessions of all QR channels.
type Bridge struct {
	st        *kstore.Store
	box       *auth.Box
	log       *slog.Logger
	db        *sql.DB
	container *sqlstore.Container
	ctx       context.Context
	cancel    context.CancelFunc

	mu       sync.RWMutex
	sessions map[int64]*session

	media    *mediaStore
	upstream interface {
		ServeHTTP(http.ResponseWriter, *http.Request)
	}
	hc *http.Client
	wg sync.WaitGroup
}

// Open opens the session database at path (created if missing).
func Open(path string, st *kstore.Store, box *auth.Box, log *slog.Logger) (*Bridge, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open whatsapp database: %w", err)
	}
	if log == nil {
		log = slog.Default()
	}
	container := sqlstore.NewWithDB(db, "sqlite3", slogLogger{log, "store"})
	if err := container.Upgrade(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("upgrade whatsapp database: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	graph, _ := url.Parse("https://graph.facebook.com")
	return &Bridge{st: st, box: box, log: log, db: db, container: container, ctx: ctx, cancel: cancel,
		sessions: map[int64]*session{}, media: newMediaStore(), upstream: newUpstream(graph),
		hc: &http.Client{Timeout: 30 * time.Second}}, nil
}

// Start reconnects every paired channel and keeps the media store clean until
// ctx ends.
func (b *Bridge) Start(ctx context.Context) error {
	list, err := b.st.ListWAChannels(ctx, 0)
	if err != nil {
		return err
	}
	for _, c := range list {
		s, err := b.newSession(c)
		if err != nil {
			b.log.Error("whatsapp channel skipped", "channel", c.ID, "error", err)
			continue
		}
		if c.JID != "" {
			go b.reconnect(s)
		}
	}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				b.media.sweep()
			case <-ctx.Done():
				return
			case <-b.ctx.Done():
				return
			}
		}
	}()
	return nil
}

// reconnect brings a paired channel online after a start, retrying until it
// works, the channel is replaced or the bridge closes.
func (b *Bridge) reconnect(s *session) {
	for delay := time.Second; ; delay = min(delay*2, 5*time.Minute) {
		err := b.connect(s, false)
		if err == nil || errors.Is(err, errNoDevice) {
			return
		}
		b.log.Warn("whatsapp connect failed", "channel", s.id, "error", err)
		select {
		case <-time.After(delay):
		case <-b.ctx.Done():
			return
		case <-s.done:
			return
		}
	}
}

// Close disconnects every session. Paired devices stay paired.
func (b *Bridge) Close() {
	b.cancel()
	b.mu.Lock()
	for _, s := range b.sessions {
		if cli := s.client(); cli != nil {
			cli.Disconnect()
		}
	}
	b.mu.Unlock()
	b.wg.Wait()
	_ = b.db.Close()
}

func (b *Bridge) session(id int64) *session {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.sessions[id]
}

func (b *Bridge) newSession(c kstore.WAChannel) (*session, error) {
	token, err := b.box.Open(c.AccessTokenEnc)
	if err != nil {
		return nil, err
	}
	secret, err := b.box.Open(c.AppSecretEnc)
	if err != nil {
		return nil, err
	}
	s := &session{id: c.ID, ch: c, token: string(token), secret: string(secret), status: StatusLoggedOut,
		lids: map[string]bool{}, refs: newRefCache(5000), jobs: make(chan func(), 256), done: make(chan struct{})}
	b.mu.Lock()
	b.sessions[c.ID] = s
	b.mu.Unlock()
	b.wg.Add(1)
	go func() { defer b.wg.Done(); s.run(b.ctx) }()
	return s, nil
}

// Created is a new channel with the credentials its Libredesk inbox needs.
type Created struct {
	ID                     int64
	PhoneNumberID, WABAID  string
	AccessToken, AppSecret string
}

func randomID() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(9e14))
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(n.Int64()+1e14, 10), nil
}

// NewChannel records a channel with fresh synthetic ids and credentials and
// makes the Graph routes answer for it, which Libredesk needs while it checks
// the inbox. Link it once the inbox exists, or Remove it when that fails.
func (b *Bridge) NewChannel(ctx context.Context, domainID, helpdeskID int64, name string) (Created, error) {
	phone, err := randomID()
	if err != nil {
		return Created{}, err
	}
	waba, err := randomID()
	if err != nil {
		return Created{}, err
	}
	out := Created{PhoneNumberID: phone, WABAID: waba, AccessToken: rand.Text(), AppSecret: rand.Text()}
	tokenEnc, err := b.box.Seal([]byte(out.AccessToken))
	if err != nil {
		return Created{}, err
	}
	secretEnc, err := b.box.Seal([]byte(out.AppSecret))
	if err != nil {
		return Created{}, err
	}
	c, err := b.st.CreateWAChannel(ctx, kstore.WAChannel{DomainID: domainID, HelpdeskID: helpdeskID, Name: name,
		PhoneNumberID: phone, WABAID: waba, AccessTokenEnc: tokenEnc, AppSecretEnc: secretEnc})
	if err != nil {
		return Created{}, err
	}
	if _, err := b.newSession(c); err != nil {
		_ = b.st.DeleteWAChannel(ctx, c.ID)
		return Created{}, err
	}
	out.ID = c.ID
	return out, nil
}

// Link records the inbox and panel row of a created channel and starts
// pairing, so State soon returns a QR code.
func (b *Bridge) Link(ctx context.Context, id, metaChannelID, inboxID int64) error {
	s := b.session(id)
	if s == nil {
		return ErrNotFound
	}
	if err := b.st.LinkWAChannel(ctx, id, metaChannelID, inboxID); err != nil {
		return err
	}
	s.mu.Lock()
	s.ch.InboxID, s.ch.MetaChannelID = inboxID, metaChannelID
	s.mu.Unlock()
	return b.connect(s, true)
}

// State is the pairing state the web UI polls.
type State struct {
	Status string
	QR     string // the code to render while Status is "pairing"
	Number string // the paired number once known
}

func (b *Bridge) State(id int64) (State, error) {
	s := b.session(id)
	if s == nil {
		return State{}, ErrNotFound
	}
	s.mu.Lock()
	st := State{Status: s.status, QR: s.qr}
	s.mu.Unlock()
	st.Number = s.display()
	return st, nil
}

var errNoDevice = errors.New("wabridge: device no longer paired")

// connect starts a WhatsApp client for the session: a new device that waits
// for the QR code to be scanned when pair is true, else the paired device.
func (b *Bridge) connect(s *session, pair bool) error {
	var dev *store.Device
	if pair {
		dev = b.container.NewDevice()
	} else {
		s.mu.Lock()
		jid, err := types.ParseJID(s.ch.JID)
		s.mu.Unlock()
		if err == nil {
			dev, err = b.container.GetDevice(b.ctx, jid)
		}
		if err != nil {
			return err
		}
		if dev == nil {
			s.setState(StatusLoggedOut, "")
			b.setJID(s, "")
			return errNoDevice
		}
	}
	cli := whatsmeow.NewClient(dev, slogLogger{b.log, "client"})
	cli.AddEventHandler(func(evt any) { b.event(s, cli, evt) })
	var qr <-chan whatsmeow.QRChannelItem
	if pair {
		var err error
		if qr, err = cli.GetQRChannel(b.ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	old := s.cli
	s.cli = cli
	s.status, s.qr = StatusConnecting, ""
	if pair {
		s.status = StatusPairing
	}
	s.mu.Unlock()
	if old != nil {
		old.Disconnect()
	}
	if err := cli.Connect(); err != nil {
		s.mu.Lock()
		if s.cli == cli {
			s.cli, s.status = nil, StatusLoggedOut
		}
		s.mu.Unlock()
		return err
	}
	if pair {
		go b.watchQR(s, cli, qr)
	}
	return nil
}

func (b *Bridge) watchQR(s *session, cli *whatsmeow.Client, items <-chan whatsmeow.QRChannelItem) {
	for item := range items {
		if s.client() != cli {
			return
		}
		switch item.Event {
		case whatsmeow.QRChannelEventCode:
			s.setState(StatusPairing, item.Code)
		case whatsmeow.QRChannelSuccess.Event:
			s.setState(StatusConnecting, "")
		default: // timeout, error or an outdated or wrong WhatsApp client
			b.log.Info("whatsapp pairing ended", "channel", s.id, "event", item.Event, "error", item.Error)
			s.setState(StatusLoggedOut, "")
			cli.Disconnect()
			return
		}
	}
}

func (b *Bridge) setJID(s *session, jid string) {
	s.mu.Lock()
	s.ch.JID = jid
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(b.ctx), 5*time.Second)
	defer cancel()
	if err := b.st.SetWAChannelJID(ctx, s.id, jid); err != nil {
		b.log.Error("whatsapp device not saved", "channel", s.id, "error", err)
	}
}

// Disconnect logs the number out of WhatsApp and forgets the device. The
// channel and its inbox stay, so Reconnect can pair it again.
func (b *Bridge) Disconnect(ctx context.Context, id int64) error {
	s := b.session(id)
	if s == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	cli, jidText := s.cli, s.ch.JID
	s.cli, s.status, s.qr = nil, StatusLoggedOut, ""
	s.mu.Unlock()
	var dev *store.Device
	if cli != nil {
		dev = cli.Store
		if dev.ID != nil {
			_ = cli.Logout(ctx) // best effort: the phone may have unlinked it already
		}
		cli.Disconnect()
	} else if jid, err := types.ParseJID(jidText); err == nil {
		dev, _ = b.container.GetDevice(ctx, jid)
	}
	if dev != nil && dev.ID != nil {
		_ = b.container.DeleteDevice(ctx, dev)
	}
	b.setJID(s, "")
	return nil
}

// Reconnect brings a channel back online: the paired device when there is
// one, else a new pairing with a new QR code.
func (b *Bridge) Reconnect(ctx context.Context, id int64) error {
	s := b.session(id)
	if s == nil {
		return ErrNotFound
	}
	s.mu.Lock()
	cli, jid := s.cli, s.ch.JID
	s.mu.Unlock()
	if cli != nil && jid != "" && cli.IsConnected() && cli.IsLoggedIn() {
		return nil
	}
	if jid != "" {
		if err := b.connect(s, false); err == nil || !errors.Is(err, errNoDevice) {
			return err
		}
	}
	return b.connect(s, true)
}

// Remove logs the number out and deletes the channel's record.
func (b *Bridge) Remove(ctx context.Context, id int64) error {
	if b.session(id) != nil {
		_ = b.Disconnect(ctx, id)
	}
	b.mu.Lock()
	s := b.sessions[id]
	delete(b.sessions, id)
	b.mu.Unlock()
	if s != nil {
		close(s.done)
	}
	b.media.dropChannel(id)
	return b.st.DeleteWAChannel(ctx, id)
}

// event handles what the WhatsApp client reports.
func (b *Bridge) event(s *session, cli *whatsmeow.Client, evt any) {
	if s.client() != cli {
		return // from a client that was replaced
	}
	defer func() {
		if r := recover(); r != nil {
			b.log.Error("whatsapp event panicked", "channel", s.id, "panic", r)
		}
	}()
	switch e := evt.(type) {
	case *events.PairSuccess:
		b.setJID(s, e.ID.String())
	case *events.Connected:
		s.setState(StatusConnected, "")
	case *events.Disconnected:
		s.mu.Lock()
		if s.status == StatusConnected {
			s.status = StatusConnecting
		}
		s.mu.Unlock()
	case *events.LoggedOut:
		s.mu.Lock()
		if s.cli == cli {
			s.cli, s.status, s.qr = nil, StatusLoggedOut, ""
		}
		s.mu.Unlock()
		cli.Disconnect()
		if cli.Store.ID != nil {
			_ = b.container.DeleteDevice(b.ctx, cli.Store)
		}
		b.setJID(s, "")
	case *events.Message:
		if !s.enqueue(func() { b.receive(s, cli, e) }) {
			b.log.Warn("whatsapp message dropped: queue full", "channel", s.id)
		}
	case *events.Receipt:
		s.enqueue(func() { b.receipt(s, e) })
	}
}
