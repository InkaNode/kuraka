package wabridge

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/InkaNode/kuraka/internal/auth"
	kstore "github.com/InkaNode/kuraka/internal/store"
)

func TestOpenCreatesSessionDatabase(t *testing.T) {
	dir := t.TempDir()
	if got := DBPath(filepath.Join(dir, "kuraka.db")); got != filepath.Join(dir, "whatsapp.db") {
		t.Fatalf("DBPath %q", got)
	}
	st, err := kstore.Open(filepath.Join(dir, "kuraka.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, err := auth.NewBox(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(DBPath(filepath.Join(dir, "kuraka.db")), st, box, nil)
	if err != nil {
		t.Fatal(err)
	}
	if devices, err := b.container.GetAllDevices(b.ctx); err != nil || len(devices) != 0 {
		t.Fatalf("devices %v %v", devices, err)
	}
	if _, err := b.State(1); err != ErrNotFound {
		t.Fatalf("unknown channel: %v", err)
	}
	b.Close()
}
