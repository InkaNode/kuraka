package wabridge

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

const (
	maxMediaBytes      = 100 << 20 // Libredesk's largest download cap
	maxMediaStoreBytes = 256 << 20
	mediaTTL           = time.Hour
)

var errMediaTooLarge = errors.New("media too large")

type mediaItem struct {
	id      string
	channel int64
	data    []byte
	mime    string
	name    string
	expires time.Time
}

// mediaStore keeps media in memory only for as long as Libredesk needs it:
// files received from WhatsApp until Libredesk downloads them, and files
// Libredesk uploads until it sends them. It is bounded in total size and age.
type mediaStore struct {
	mu    sync.Mutex
	items map[string]*mediaItem
	order []string // oldest first
	total int64
	max   int64
	ttl   time.Duration
	now   func() time.Time
}

func newMediaStore() *mediaStore {
	return &mediaStore{items: map[string]*mediaItem{}, max: maxMediaStoreBytes, ttl: mediaTTL, now: time.Now}
}

func (m *mediaStore) put(channel int64, data []byte, mime, name string) (string, error) {
	if int64(len(data)) > maxMediaBytes || int64(len(data)) > m.max {
		return "", errMediaTooLarge
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	id := hex.EncodeToString(raw)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked()
	for m.total+int64(len(data)) > m.max && len(m.order) > 0 {
		m.removeLocked(m.order[0])
	}
	m.items[id] = &mediaItem{id: id, channel: channel, data: data, mime: mime, name: name, expires: m.now().Add(m.ttl)}
	m.order = append(m.order, id)
	m.total += int64(len(data))
	return id, nil
}

func (m *mediaStore) get(id string) (*mediaItem, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked()
	it, ok := m.items[id]
	return it, ok
}

func (m *mediaStore) delete(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removeLocked(id)
}

// dropChannel forgets the media of a deleted channel.
func (m *mediaStore) dropChannel(channel int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, it := range m.items {
		if it.channel == channel {
			m.removeLocked(id)
		}
	}
}

func (m *mediaStore) sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked()
}

func (m *mediaStore) sweepLocked() {
	now := m.now()
	for id, it := range m.items {
		if now.After(it.expires) {
			m.removeLocked(id)
		}
	}
}

func (m *mediaStore) removeLocked(id string) {
	it, ok := m.items[id]
	if !ok {
		return
	}
	delete(m.items, id)
	m.total -= int64(len(it.data))
	for i, o := range m.order {
		if o == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
}
