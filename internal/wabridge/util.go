package wabridge

import (
	"fmt"
	"log/slog"
	"sync"

	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// msgRef is what the bridge remembers of a message: where it sits, to quote
// it in a reply, and (for messages it sent) the number it went to, which marks
// the message as one whose delivery and read receipts are reported.
type msgRef struct {
	chat, sender types.JID
	text, to     string
}

// refCache is a bounded, oldest-first cache of message refs.
type refCache struct {
	mu    sync.Mutex
	items map[string]msgRef
	order []string
	max   int
}

func newRefCache(max int) *refCache { return &refCache{items: map[string]msgRef{}, max: max} }

func (c *refCache) put(id string, r msgRef) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[id]; !ok {
		c.order = append(c.order, id)
		for len(c.order) > c.max {
			delete(c.items, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.items[id] = r
}

func (c *refCache) get(id string) (msgRef, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.items[id]
	return r, ok
}

// slogLogger lets whatsmeow log through Kuraka's logger, without its debug noise.
type slogLogger struct {
	log    *slog.Logger
	module string
}

func (l slogLogger) Warnf(msg string, args ...any) {
	l.log.Warn(fmt.Sprintf(msg, args...), "module", "whatsmeow/"+l.module)
}
func (l slogLogger) Errorf(msg string, args ...any) {
	l.log.Error(fmt.Sprintf(msg, args...), "module", "whatsmeow/"+l.module)
}
func (l slogLogger) Infof(string, ...any)  {}
func (l slogLogger) Debugf(string, ...any) {}
func (l slogLogger) Sub(module string) waLog.Logger {
	return slogLogger{l.log, l.module + "/" + module}
}
